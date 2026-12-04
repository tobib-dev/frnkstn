package main

import (
	"context"
	"fmt"
	"strconv"

	"charm.land/log/v2"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	github "github.com/tobib-dev/frnkstn/internal/github"
)

type userInfo struct {
	userID   string
	name     string
	username string
	timezone string
	location string
}

// getUser fetches the local account linked to a GitHub identity.
func getUser(githubID int64, apiAddress string) (userInfo, error) {
	log.Info("getUser", "github_id", githubID)

	conn, err := newGRPCClient(apiAddress)
	if err != nil {
		return userInfo{}, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
	defer cancel()
	response, err := usersV1.NewUserServiceClient(
		conn,
	).GetUserByGHID(
		ctx,
		&usersV1.GetUserByGHIDRequest{
			GithubUserId: strconv.FormatInt(
				githubID,
				10,
			),
		},
	)
	if err != nil {
		return userInfo{}, fmt.Errorf("get user: %w", err)
	}
	if response.UserId == "" {
		return userInfo{}, fmt.Errorf("get user returned no user ID")
	}
	return userInfo{userID: response.UserId, name: response.Name, username: response.Username}, nil
}

func createUser(name, username, timezone, location string, identity github.User, apiAddress string) (string, error) {
	log.Info("creating user", "github_user_id", identity)
	conn, err := newGRPCClient(apiAddress)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
	defer cancel()
	response, err := usersV1.NewUserServiceClient(
		conn,
	).CreateUser(
		ctx,
		&usersV1.CreateUserRequest{
			Username: username,
			Name:     name,
			Timezone: timezone,
			Location: location,
			GithubUserId: strconv.FormatInt(
				identity.ID,
				10,
			),
		},
	)
	if err != nil {
		return "", err
	}
	if response.UserId == "" {
		return "", fmt.Errorf("create user returned no user ID")
	}
	log.Info("successfully created user", "username", response.Username, "location", "main.createUser")
	return response.UserId, nil
}

func currentUser(accessToken bearerToken, apiAddress string) (userInfo, error) {
	conn, err := newGRPCClient(apiAddress)
	if err != nil {
		return userInfo{}, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
	defer cancel()
	response, err := usersV1.NewUserServiceClient(conn).GetUser(bearerContext(ctx, accessToken), &usersV1.GetUserRequest{})
	if err != nil {
		return userInfo{}, err
	}
	return userInfo{userID: response.UserId, name: response.Name, username: response.Username, timezone: response.Timezone, location: response.Location}, nil
}

// getGitHubUser resolves the authenticated GitHub identity in the SSH server.
func getGitHubUser(accessToken string) (github.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
	defer cancel()

	log.Info("getGitHubUser")
	return github.GetUser(ctx, accessToken)
}

func updateUser(user userInfo, accessToken bearerToken, apiAddress string) (userInfo, error) {
	if user.userID == "" {
		return userInfo{}, fmt.Errorf("cannot update profile without user ID")
	}
	conn, err := newGRPCClient(apiAddress)
	if err != nil {
		return userInfo{}, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
	defer cancel()
	ctx = bearerContext(ctx, accessToken)
	response, err := usersV1.NewUserServiceClient(
		conn,
	).UpdateUser(
		ctx,
		&usersV1.UpdateUserRequest{
			Name:     user.name,
			Username: user.username,
			Timezone: user.timezone,
			Location: user.location,
		},
	)
	if err != nil {
		return userInfo{}, fmt.Errorf("update user: %w", err)
	}
	if response.UserId != user.userID {
		return userInfo{}, fmt.Errorf("invalid user update response")
	}
	return userInfo{userID: response.UserId, name: response.Name, username: response.Username, timezone: response.Timezone, location: response.Location}, nil
}

func deleteUser(accessToken bearerToken, apiAddress string) error {
	if accessToken.value == "" {
		return fmt.Errorf("cannot delete account without access token")
	}
	conn, err := newGRPCClient(apiAddress)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), authRequestTimeout)
	defer cancel()
	ctx = bearerContext(ctx, accessToken)
	_, err = usersV1.NewUserServiceClient(conn).DeleteUser(ctx, &usersV1.DeleteUserRequest{})
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}
