package messaging

import (
	"context"
	"fmt"
	"time"

	rmq "github.com/rabbitmq/rabbitmq-amqp-go-client/pkg/rabbitmqamqp"
)

func (q *rabbitQueue) Publish(ctx context.Context, exchange, key string, body []byte) (bool, error) {
	publisher, closePublisher, err := q.declarePublisher(ctx, exchange, key)
	if err != nil {
		return false, err
	}
	return publishMessage(ctx, publisher, closePublisher, body)
}

func publishMessage(
	ctx context.Context,
	publisher *rmq.Publisher,
	closePublisher func(
		context.Context,
	) error,
	body []byte,
) (bool, error) {
	defer closeMessagingResource(closePublisher)

	// The installed AMQP client sets Header.Durable=true when no header is supplied.
	result, err := publisher.Publish(ctx, rmq.NewMessage(body))
	if err != nil {
		return false, fmt.Errorf("publish message: %w", err)
	}
	if result == nil {
		return false, fmt.Errorf("publish message returned no result")
	}
	_, routed := result.Outcome.(*rmq.StateAccepted)
	return routed, nil
}

func closeMessagingResource(closeResource func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = closeResource(ctx)
}
