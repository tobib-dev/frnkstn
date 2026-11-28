package messaging

import (
	"context"
	"fmt"

	"github.com/rabbitmq/rabbitmq-stream-go-client/pkg/amqp"
	"github.com/rabbitmq/rabbitmq-stream-go-client/pkg/stream"
)

type Stream interface {
	Publish(context.Context, []byte) error
	Close() error
	// Subscribe(context.Context)
}

type rabbitStream struct {
	env      *stream.Environment
	producer *stream.Producer
}

func NewRabbitStream(uri, name string,
) (*rabbitStream, error) {
	env, err := stream.NewEnvironment(
		stream.NewEnvironmentOptions().SetUri(uri),
	)
	if err != nil {
		return nil,
			fmt.Errorf("create stream environment: %w", err)
	}

	if err := env.DeclareStream(name,
		stream.NewStreamOptions()); err != nil {
		return nil,
			fmt.Errorf("declare stream %q: %w", name, err)
	}

	producer, err := env.NewProducer(
		name, stream.NewProducerOptions())
	if err != nil {
		_ = env.Close()
		return nil,
			fmt.Errorf("create stream producer: %w", err)
	}

	return &rabbitStream{
		env:      env,
		producer: producer,
	}, nil
}

/*
 * Close stream only during server shutdown
 */
func (rs *rabbitStream) Close() error {
	if err := rs.producer.Close(); err != nil {
		return fmt.Errorf("close stream producer: %w", err)
	}
	if err := rs.env.Close(); err != nil {
		return fmt.Errorf("close stream environment: %w", err)
	}
	return nil
}

func (rs *rabbitStream) Publish(
	ctx context.Context, msg []byte,
) error {
	confirms := rs.producer.NotifyPublishConfirmation()

	if err := rs.producer.Send(
		amqp.NewMessage(msg)); err != nil {
		return fmt.Errorf("send message to stream: %w", err)
	}

	select {
	case confirmation, ok := <-confirms:
		if !ok {
			return fmt.Errorf("publish-confirmation channel closed")
		}

		for _, status := range confirmation {
			if !status.IsConfirmed() {
				return fmt.Errorf("could not publish stream message")
			}
		}

		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
