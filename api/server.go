package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net"
	"os"
	"strconv"

	dmsV1 "github.com/tobib-dev/frnkstn-proto/dms/v1"
	friendsV1 "github.com/tobib-dev/frnkstn-proto/friends/v1"
	logsv1 "github.com/tobib-dev/frnkstn-proto/logs/v1"
	moderationsv1 "github.com/tobib-dev/frnkstn-proto/moderations"
	ntfnV1 "github.com/tobib-dev/frnkstn-proto/notifications/v1"
	serverV1 "github.com/tobib-dev/frnkstn-proto/servers/v1"
	sessionsV1 "github.com/tobib-dev/frnkstn-proto/sessions/v1"
	usersV1 "github.com/tobib-dev/frnkstn-proto/users/v1"

	"github.com/tobib-dev/frnkstn/api/internal/db"
	"github.com/tobib-dev/frnkstn/internal/rpclog"

	"github.com/joho/godotenv"
	"google.golang.org/grpc"
)

type Config struct {
	sshDeviceSecret string
	server          GRPCServerConfig
	db              DBConfig
	brokerURI       string
	signingKey      string
	logger          *slog.Logger
	env             string
}

type GRPCServerConfig struct {
	port int
}

type DBConfig struct {
	dbURL   string
	session db.DB
}

func main() {
	godotenv.Load("../.env")

	environment := os.Getenv("ENVIRONMENT")
	logFile := os.Getenv("LOGFILE")
	jwtKey := os.Getenv("SIGNING_KEY")
	if len(jwtKey) < 32 {
		log.Fatal("SIGNING_KEY must be at least 32 bytes")
	}

	dbUser := os.Getenv("DB_USER")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbUrl := os.Getenv("DB_URL")
	apiPortString := os.Getenv("API_PORT")
	queueBrokerURI := os.Getenv("RABBITMQ_BROKER_URI")

	apiPort, err := strconv.Atoi(apiPortString)
	if err != nil {
		log.Fatalf("failed to parse API Port: %v", err)
	}

	deviceSecret := os.Getenv("SSH_DEVICE_SECRET")
	if deviceSecret != "" && len(deviceSecret) < 32 {
		log.Fatal("SSH_DEVICE_SECRET must be at least 32 bytes")
	}
	cfg := Config{
		sshDeviceSecret: deviceSecret,
		server: GRPCServerConfig{
			port: apiPort,
		},
		brokerURI:  queueBrokerURI,
		signingKey: jwtKey,
		env:        environment,
	}

	lis, err := net.Listen("tcp", fmt.Sprintf(":%v", cfg.server.port))
	if err != nil {
		log.Fatalf("failed to listen: %v", err)
	}
	defer lis.Close()

	// Initialize logger
	logger, logfile, err := initializeLogger(logFile)
	if err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}
	defer logfile.Close()
	cfg.logger = logger

	db, err := db.New(dbUrl, dbUser, dbPassword)
	if err != nil {
		logger.Error("failed to start Scylla DB session", "error", err)
	}
	defer db.Close()

	// Run database migrations
	if err := db.Migrate(
		context.Background(),
	); err != nil {
		log.Fatalf("failed to run migrations: %v", err)
	}
	cfg.db = DBConfig{
		dbURL:   dbUrl,
		session: *db,
	}

	server := grpc.NewServer(
		grpc.StatsHandler(
			rpclog.Handler{
				Message: "api request completed",
				Log:     logger.Info,
			},
		),
	)

	// Inject DB into services and register services
	userService := NewUserService(&cfg)
	sessionService := NewSessionService(&cfg)
	friendshipService := NewFriendService(&cfg)
	notificationService := NewNotificationService(&cfg)
	if err := notificationService.StartNotificationConsumer(context.Background()); err != nil {
		logger.Error("failed to subscribe to message notifications", "error", err)
	}
	directMessageService := NewDMService(&cfg)
	serverMessages := db
	serverService := NewServerService(&cfg, serverMessages)
	cleanupCtx, cancelCleanup := context.WithCancel(context.Background())
	defer cancelCleanup()
	if err := serverService.StartServerConsumer(cleanupCtx); err != nil {
		logger.Error("failed to start server cleanup consumer", "error", err)
	}

	usersV1.RegisterUserServiceServer(server, userService)
	logsv1.RegisterLogsServiceServer(server, NewLogsService(logFile, os.Getenv("LOGS_TOKEN")))
	sessionsV1.RegisterSessionServiceServer(server, sessionService)
	friendsV1.RegisterFriendServiceServer(server, friendshipService)
	dmsV1.RegisterDMServiceServer(server, directMessageService)
	ntfnV1.RegisterN10NServiceServer(server, notificationService)
	serverV1.RegisterServerServiceServer(server, serverService)
	moderationsv1.RegisterModerationServiceServer(server, serverService)

	logger.Info("frnkstn started", "port", cfg.server.port, "environment", cfg.env)
	if err := server.Serve(lis); err != nil {
		log.Fatalf("failed to serve: %v", err)
	}
}
