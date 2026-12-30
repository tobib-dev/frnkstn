package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/gocql/gocql"
	sessionsV1 "github.com/tobib-dev/frnkstn-proto/sessions/v1"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"
	"github.com/tobib-dev/frnkstn/api/internal/db"
	githubauth "github.com/tobib-dev/frnkstn/internal/github"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type testUserStore struct {
	user         db.User
	err          error
	lookedUp     int64
	creates      int
	updates      int
	deletes      int
	users        map[gocql.UUID]db.User
	presenceUser gocql.UUID
	lastSeen     time.Time
}

func (s *testUserStore) TouchUserPresence(_ context.Context, userID gocql.UUID, seenAt time.Time) error {
	s.presenceUser, s.lastSeen = userID, seenAt
	return s.err
}

func (s *testUserStore) GetUserPresence(context.Context, gocql.UUID) (time.Time, error) {
	return s.lastSeen, s.err
}

func (s *testUserStore) GetUserByGitHubID(_ context.Context, id int64) (db.User, error) {
	s.lookedUp = id
	return s.user, s.err
}
func (s *testUserStore) CreateUser(_ context.Context, user db.User) (db.User, error) {
	s.creates++
	user.ID = gocql.TimeUUID()
	s.user = user
	return user, s.err
}

func (s *testUserStore) GetUserIDByUsername(_ context.Context, username string) (gocql.UUID, error) {
	if s.user.Username == username {
		return s.user.ID, s.err
	}
	return gocql.UUID{}, s.err
}

func (s *testUserStore) GetUserByID(_ context.Context, id gocql.UUID) (db.User, error) {
	if user, ok := s.users[id]; ok {
		return user, s.err
	}
	if s.user.ID != id {
		return db.User{}, gocql.ErrNotFound
	}
	return s.user, s.err
}

func (s *testUserStore) UpdateUser(
	_ context.Context,
	user db.User,
	params db.UpdateUserParams,
) (db.User, error) {
	s.updates++
	if s.err != nil {
		return db.User{}, s.err
	}
	user.Name = params.Name
	user.Username = params.Username
	user.Timezone = params.Timezone
	user.Location = params.Location
	s.user = user
	return user, nil
}

func (s *testUserStore) DeleteUser(_ context.Context, _ db.User) error {
	s.deletes++
	return s.err
}

type testSessionStore struct {
	params  db.CreateSessionParams
	creates int
}

type testInternalRefreshTokenStore struct {
	token db.InternalRefreshToken
}

func (s *testInternalRefreshTokenStore) GetInternalRefreshTokenByGitHubID(
	context.Context,
	int64,
) (db.InternalRefreshToken, error) {
	if s.token.Token == "" {
		return db.InternalRefreshToken{}, gocql.ErrNotFound
	}
	return s.token, nil
}

func (s *testInternalRefreshTokenStore) CreateInternalRefreshToken(
	_ context.Context,
	token db.InternalRefreshToken,
) error {
	s.token = token
	return nil
}

func (s *testSessionStore) CreateSession(
	_ context.Context,
	params db.CreateSessionParams,
) (db.Session, error) {
	s.params = params
	s.creates++
	return db.Session{ID: gocql.TimeUUID(), UserID: params.UserID}, nil
}
func (s *testSessionStore) GetSession(context.Context, db.GetSessionParams) (db.Session, error) {
	return db.Session{}, gocql.ErrNotFound
}

func (s *testSessionStore) GetSessionByUser(
	context.Context,
	db.GetSessionByUserParams,
) (db.SessionByUser, error) {
	return db.SessionByUser{}, gocql.ErrNotFound
}

func (s *testSessionStore) UpdateSession(context.Context, db.UpdateSessionParams) (db.Session, error) {
	return db.Session{}, gocql.ErrNotFound
}

func TestGetUserByGitHubID(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{
			"found",
			nil,
			codes.OK,
		},
		{
			"missing",
			gocql.ErrNotFound,
			codes.NotFound,
		},
		{
			"database failure",
			errors.New(
				"database down",
			),
			codes.Internal,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &testUserStore{user: db.User{ID: gocql.TimeUUID(), Username: "alice"}, err: tt.err}
			service := &UserService{cfg: &Config{logger: slog.Default()}, store: store}
			resp, err := service.GetUserByGHID(
				context.Background(),
				&usersV1.GetUserByGHIDRequest{
					GithubUserId: "123",
				},
			)
			if status.Code(err) != tt.code || store.lookedUp != 123 {
				t.Fatalf("lookup=%d err=%v", store.lookedUp, err)
			}
			if err == nil && resp.UserId != store.user.ID.String() {
				t.Fatal("wrong local user returned")
			}
		})
	}
}

func TestCreateUserGeneratesLocalID(t *testing.T) {
	store := &testUserStore{}
	service := &UserService{cfg: &Config{logger: slog.Default()}, store: store}
	resp, err := service.CreateUser(
		context.Background(),
		&usersV1.CreateUserRequest{
			GithubUserId: "123",
			Username:     " alice ",
			Name:         "Alice",
			Timezone:     "America/Chicago",
			Location:     "Chicago",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if store.user.GitHubID != 123 ||
		store.user.Username != "alice" ||
		store.user.Name != "Alice" ||
		store.user.Timezone != "America/Chicago" ||
		store.user.Location != "Chicago" ||
		resp.UserId != store.user.ID.String() {
		t.Fatal("user was not created with a backend-generated ID")
	}
}

func TestCreateUserRejectsInvalidTimezone(t *testing.T) {
	service := &UserService{cfg: &Config{logger: slog.Default()}, store: &testUserStore{}}
	for _, timezone := range []string{"", "Local", "invalid/timezone"} {
		_, err := service.CreateUser(context.Background(), &usersV1.CreateUserRequest{
			GithubUserId: "123", Username: "alice", Name: "Alice", Timezone: timezone, Location: "Chicago",
		})
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("timezone %q: got %v", timezone, err)
		}
	}
}

func TestUpdateUserKeepsTimezoneForOlderClients(t *testing.T) {
	user := db.User{ID: gocql.TimeUUID(), Name: "Alice", Username: "alice", Timezone: "America/Chicago", Location: "Chicago"}
	store := &testUserStore{user: user}
	service := &UserService{cfg: &Config{logger: slog.Default(), signingKey: apiTestSigningKey}, store: store}
	response, err := service.UpdateUser(authenticatedTestContext(user.ID), &usersV1.UpdateUserRequest{Name: "Alice B", Username: "alice"})
	if err != nil || store.user.Timezone != user.Timezone || store.user.Location != user.Location || response.Timezone != user.Timezone {
		t.Fatalf("legacy profile update lost timezone or location: %v, %+v", err, store.user)
	}
}

func TestGetUserReturnsSavedTimezone(t *testing.T) {
	user := db.User{ID: gocql.TimeUUID(), Timezone: "America/Chicago", Location: "Chicago"}
	service := &UserService{cfg: &Config{signingKey: apiTestSigningKey}, store: &testUserStore{user: user}}
	response, err := service.GetUser(authenticatedTestContext(user.ID), &usersV1.GetUserRequest{})
	if err != nil || response.Timezone != user.Timezone || response.Location != user.Location {
		t.Fatalf("saved profile fields were not returned: %v, %+v", err, response)
	}
}

func TestCreateSessionDerivesUserFromGitHubToken(t *testing.T) {
	id := gocql.TimeUUID()
	store := &testSessionStore{}
	tokens := &testInternalRefreshTokenStore{}
	service := &SessionService{
		cfg:    &Config{logger: slog.Default(), signingKey: apiTestSigningKey},
		store:  store,
		tokens: tokens,
		users:  &testUserStore{user: db.User{ID: id, GitHubID: 123}},
		verifyGitHubToken: func(
			context.Context,
			string,
		) (githubauth.User, error) {
			return githubauth.User{
				ID: 123,
			}, nil
		},
	}
	resp, err := service.CreateSession(
		context.Background(),
		&sessionsV1.CreateSessionRequest{
			GithubAccessToken:           "token",
			GithubAccessTokenExpiresAt:  "3600",
			GithubRefreshToken:          "refresh",
			GithubRefreshTokenExpiresAt: "7200",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if resp.UserId != id.String() ||
		resp.InternalAccessToken == "" ||
		resp.InternalRefreshToken == "" ||
		store.params.UserID != id ||
		store.params.GitHubRefreshToken != "refresh" ||
		store.params.GitHubAccessTokenExpiresAt.IsZero() {
		t.Fatal("session missing user or token data")
	}
}

func TestDeleteUserLoadsUserBeforeDeleting(t *testing.T) {
	user := db.User{ID: gocql.TimeUUID(), GitHubID: 123, Name: "Alice", Username: "alice"}
	store := &testUserStore{user: user}
	service := &UserService{cfg: &Config{logger: slog.Default(), signingKey: apiTestSigningKey}, store: store}
	response, err := service.DeleteUser(authenticatedTestContext(user.ID), &usersV1.DeleteUserRequest{})
	if err != nil || response.Status == "" || store.deletes != 1 {
		t.Fatalf("delete failed: response=%v error=%v deletes=%d", response, err, store.deletes)
	}
}

func (s *testInternalRefreshTokenStore) GetInternalRefreshToken(
	_ context.Context, value string,
) (db.InternalRefreshToken, error) {
	if s.token.Token != value {
		return db.InternalRefreshToken{}, gocql.ErrNotFound
	}
	return s.token, nil
}
