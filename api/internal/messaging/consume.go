package messaging

import (
	"context"
	"fmt"
)

func (q *rabbitQueue) Consume(ctx context.Context, exchange string) (Consumer, error) {
	conn, name, err := q.connect(ctx, exchange, true)
	if err != nil {
		return nil, err
	}
	consumer, err := conn.NewConsumer(ctx, name, nil)
	if err != nil {
		closeMessagingResource(conn.Close)
		return nil, fmt.Errorf("create subscriber: %w", err)
	}
	return &rabbitConsumer{consumer: consumer, conn: conn}, nil
}
