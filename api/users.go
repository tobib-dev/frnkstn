package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/gocql/gocql"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	"github.com/tobib-dev/frnkstn/api/internal/db"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type UserService struct {
	cfg   *Config
	store db.UserStore
	usersV1.UnimplementedUserServiceServer
}

func NewUserService(cfg *Config) *UserService {
	return &UserService{cfg: cfg, store: &cfg.db.session}
}

func (serv *UserService) CreateUser(
	ctx context.Context,
	guest *usersV1.CreateUserRequest,
) (*usersV1.CreateUserResponse, error) {
	username := strings.TrimSpace(guest.Username)
	location := strings.TrimSpace(guest.Location)
	timezone := strings.TrimSpace(guest.Timezone)
	userID := gocql.TimeUUID()
	if username == "" {
		return nil, status.Error(codes.InvalidArgument, "username is required")
	}
	if (location != "" || timezone != "") && (location == "" || !validTimezone(timezone)) {
		return nil, status.Error(codes.InvalidArgument, "location and a valid timezone are required")
	}
	existingUserID, err := serv.store.GetUserIDByUsername(ctx, username)
	if err != nil && !errors.Is(err, gocql.ErrNotFound) {
		serv.cfg.logger.Error("failed to verify username availability", "error", err, "username", username)
		return nil, status.Error(codes.Internal, "could verify username availability")
	}
	if existingUserID != (gocql.UUID{}) {
		return nil, status.Error(codes.AlreadyExists, "username already exists")
	}

	githubID, err := strconv.ParseInt(guest.GithubUserId, 10, 64)
	if err != nil || githubID <= 0 {
		return nil, status.Error(codes.InvalidArgument, "GitHub ID is required")
	}

	user, err := serv.store.CreateUser(ctx, db.User{
		ID:       userID,
		GitHubID: githubID,
		Name:     guest.Name,
		Username: username,
		Timezone: timezone,
		Location: location,
	})
	if err != nil {
		serv.cfg.logger.Error("failed to create user", "error", err)
		return nil, status.Error(codes.Internal, "could not create user")
	}
	serv.cfg.logger.Info("user created", "name", user.Name, "username", user.Username)
	return &usersV1.CreateUserResponse{UserId: user.ID.String(), Name: user.Name, Username: user.Username}, nil
}

func validTimezone(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func (serv *UserService) UpdateUser(
	ctx context.Context,
	req *usersV1.UpdateUserRequest,
) (*usersV1.UpdateUserResponse, error) {
	username := strings.TrimSpace(req.Username)
	name := strings.TrimSpace(req.Name)
	timezone := strings.TrimSpace(req.Timezone)
	location := strings.TrimSpace(req.Location)
	if username == "" || name == "" {
		return nil, status.Error(codes.InvalidArgument, "username and name are required")
	}
	userID, err := authenticatedUserID(ctx, serv.cfg, "")
	if err != nil {
		return nil, err
	}
	id, err := serv.store.GetUserIDByUsername(ctx, username)
	if id != (gocql.UUID{}) && id != userID {
		return nil, status.Error(codes.NotFound, "username already exists, please choose a different one")
	}
	user, err := serv.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, status.Error(codes.NotFound, "user not found")
	}
	if timezone == "" && location == "" {
		timezone, location = user.Timezone, user.Location
	} else if location == "" || !validTimezone(timezone) {
		return nil, status.Error(codes.InvalidArgument, "location and a valid timezone are required")
	}

	updatedUser, err := serv.store.UpdateUser(ctx, user, db.UpdateUserParams{Username: username, Name: name, Timezone: timezone, Location: location})
	if err != nil {
		serv.cfg.logger.Error("failed to update user", "error", err, "location", "UpdateUser")
		return nil, status.Error(codes.Internal, "failed to update user")
	}
	return &usersV1.UpdateUserResponse{
		UserId:   updatedUser.ID.String(),
		Username: updatedUser.Username,
		Name:     updatedUser.Name,
		Timezone: updatedUser.Timezone,
		Location: updatedUser.Location,
	}, nil
}

func (serv *UserService) GetUser(
	ctx context.Context,
	req *usersV1.GetUserRequest,
) (*usersV1.GetUserResponse, error) {
	userID, err := authenticatedUserID(ctx, serv.cfg, "")
	if err != nil {
		return nil, err
	}
	user, err := serv.store.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gocql.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "user not found")
		}
		return nil, status.Error(codes.Internal, "failed to get user")
	}
	return &usersV1.GetUserResponse{
		UserId:   user.ID.String(),
		Username: user.Username,
		Name:     user.Name,
		Timezone: user.Timezone,
		Location: user.Location,
	}, nil
}

func (serv *UserService) GetUserByUsername(
	ctx context.Context,
	req *usersV1.GetUserByUsernameRequest,
) (*usersV1.GetUserByUsernameResponse, error) {
	if _, err := authenticatedUserID(ctx, serv.cfg, ""); err != nil {
		return nil, err
	}
	username := strings.TrimSpace(req.Username)
	userID, err := serv.store.GetUserIDByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, gocql.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "user not found")
		}
		return nil, status.Error(codes.Internal, "failed to get user")
	}

	user, err := serv.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to get user")
	}
	return &usersV1.GetUserByUsernameResponse{
		UserId:   user.ID.String(),
		Name:     user.Name,
		Username: user.Username,
	}, nil
}

func (serv *UserService) GetUserByGHID(
	ctx context.Context,
	req *usersV1.GetUserByGHIDRequest,
) (*usersV1.GetUserByGHIDResponse, error) {
	githubID, err := strconv.ParseInt(req.GithubUserId, 10, 64)
	if err != nil || githubID <= 0 {
		return nil, status.Error(codes.InvalidArgument, "GitHub ID is required")
	}
	user, err := serv.store.GetUserByGitHubID(ctx, githubID)
	if err != nil {
		serv.cfg.logger.Error("error getting user by GitHub ID", "error", err)
		if errors.Is(err, gocql.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "user not found")
		}
		return nil, status.Error(codes.Internal, "could not get user")
	}
	return &usersV1.GetUserByGHIDResponse{
		GithubUserId: req.GithubUserId,
		UserId:       user.ID.String(),
		Name:         user.Name,
		Username:     user.Username,
	}, nil
}

func (serv *UserService) DeleteUser(
	ctx context.Context,
	req *usersV1.DeleteUserRequest,
) (*usersV1.DeleteUserResponse, error) {
	userUUID, err := authenticatedUserID(ctx, serv.cfg, "")
	if err != nil {
		return nil, err
	}
	user, err := serv.store.GetUserByID(ctx, userUUID)
	if errors.Is(err, gocql.ErrNotFound) {
		return nil, status.Error(codes.NotFound, "user not found")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "could not get user")
	}
	if err := serv.store.DeleteUser(ctx, user); err != nil {
		return nil, status.Error(codes.Internal, "could not delete user")
	}
	serv.cfg.logger.Info("deleted user", "user_id", userUUID)
	return &usersV1.DeleteUserResponse{Status: "user deleted successfully"}, nil
}
