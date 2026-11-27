package messaging

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	rmq "github.com/rabbitmq/rabbitmq-amqp-go-client/pkg/rabbitmqamqp"
)

func TestNamedQueueRequiresBinding(t *testing.T) {
	queue := NewQueue("", "jobs", "")
	if err := queue.Declare(context.Background(), "exchange"); err == nil {
		t.Fatal("declare accepted a missing binding")
	}
	if _, err := queue.Publish(context.Background(), "exchange", "key", nil); err == nil {
		t.Fatal("publish accepted a missing binding")
	}
	if _, err := queue.Consume(context.Background(), "exchange"); err == nil {
		t.Fatal("consume accepted a missing binding")
	}
}

func TestTransientQueueDeliveryAndSettlement(t *testing.T) {
	uri := os.Getenv("RABBITMQ_TEST_URI")
	if uri == "" {
		t.Skip("set RABBITMQ_TEST_URI to run queue integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exchange := fmt.Sprintf("frnkstn-transient-test-%d", time.Now().UnixNano())
	conn, err := rmq.NewEnvironment(uri, nil).NewConnection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Management().DeleteExchange(ctx, exchange)
		_ = conn.Close(ctx)
	})
	queue := NewQueue(uri, "", "notifications.#")
	if err := queue.Declare(ctx, exchange); err != nil {
		t.Fatal(err)
	}
	consumer, err := queue.Consume(ctx, exchange)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeMessagingResource(consumer.Close) })
	if accepted, err := queue.Publish(ctx, exchange, "notifications.user", []byte("notification")); err != nil || !accepted {
		t.Fatalf("publish: accepted=%v error=%v", accepted, err)
	}
	delivery, err := consumer.Receive(ctx)
	if err != nil || delivery == nil {
		t.Fatalf("receive: %v", err)
	}
	if err := delivery.Requeue(ctx); err != nil {
		t.Fatal(err)
	}
	delivery, err = consumer.Receive(ctx)
	if err != nil || delivery == nil || string(delivery.Body()) != "notification" {
		t.Fatalf("requeued message lost: %v", err)
	}
	if err := delivery.Discard(ctx); err != nil {
		t.Fatal(err)
	}
}
