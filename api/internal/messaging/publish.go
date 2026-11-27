package messaging

import (
	"context"
	"fmt"

	rmq "github.com/rabbitmq/rabbitmq-amqp-go-client/pkg/rabbitmqamqp"
)

func (q *rabbitQueue) declarePublisher(ctx context.Context, exchange, key string) (*rmq.Publisher, func(context.Context) error, error) {
	conn, _, err := q.connect(ctx, exchange, false)
	if err != nil {
		return nil, nil, err
	}
	publisher, err := conn.NewPublisher(ctx, &rmq.ExchangeAddress{Exchange: exchange, Key: key}, nil)
	if err != nil {
		closeMessagingResource(conn.Close)
		return nil, nil, fmt.Errorf("create publisher: %w", err)
	}
	closePublisher := func(ctx context.Context) error {
		pubErr := publisher.Close(ctx)
		connErr := conn.Close(ctx)
		if pubErr != nil {
			return fmt.Errorf("close publisher: %w", pubErr)
		}
		if connErr != nil {
			return fmt.Errorf("close publisher connection: %w", connErr)
		}
		return nil
	}
	return publisher, closePublisher, nil
}
