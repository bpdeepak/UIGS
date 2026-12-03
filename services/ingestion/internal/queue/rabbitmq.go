// Package queue publishes ingestion events to RabbitMQ.
package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// ExchangeName is the fanout exchange identity events are published to.
	ExchangeName = "identity.events"
	// QueueName is the graph engine's queue; declared here too so no event is
	// dropped if ingestion starts first.
	QueueName = "graph.engine.queue"
	// RoutingKey is the routing key for identity events.
	RoutingKey = "identity.new"
)

// ErrNacked means the broker refused to take responsibility for a message.
var ErrNacked = errors.New("broker nacked message")

// RabbitMQPublisher publishes with publisher confirms and reconnects lazily:
// a broker restart costs one failed publish, which the outbox relay retries.
type RabbitMQPublisher struct {
	url    string
	logger *slog.Logger

	mu   sync.Mutex // serialises publishes so confirms map 1:1 to messages
	conn *amqp.Connection
	ch   *amqp.Channel
}

// NewRabbitMQPublisher connects once up front so misconfiguration fails at startup.
func NewRabbitMQPublisher(url string, logger *slog.Logger) (*RabbitMQPublisher, error) {
	p := &RabbitMQPublisher{url: url, logger: logger}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return nil, err
	}
	logger.Info("RabbitMQ publisher initialized", "exchange", ExchangeName, "queue", QueueName)
	return p, nil
}

func (p *RabbitMQPublisher) connectLocked() error {
	conn, err := amqp.Dial(p.url) // amqps:// URLs get TLS automatically
	if err != nil {
		return fmt.Errorf("connecting to RabbitMQ: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return fmt.Errorf("opening channel: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		conn.Close()
		return fmt.Errorf("enabling publisher confirms: %w", err)
	}
	if err := declareTopology(ch); err != nil {
		conn.Close()
		return err
	}
	p.conn, p.ch = conn, ch
	return nil
}

func declareTopology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(ExchangeName, "fanout", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declaring exchange: %w", err)
	}
	if _, err := ch.QueueDeclare(QueueName, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declaring queue: %w", err)
	}
	if err := ch.QueueBind(QueueName, RoutingKey, ExchangeName, false, nil); err != nil {
		return fmt.Errorf("binding queue: %w", err)
	}
	return nil
}

// Publish sends one JSON message and waits for the broker's confirm.
func (p *RabbitMQPublisher) Publish(ctx context.Context, body []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.ch == nil || p.ch.IsClosed() {
		p.resetLocked()
		if err := p.connectLocked(); err != nil {
			return err
		}
		p.logger.Info("RabbitMQ publisher reconnected")
	}

	confirm, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, ExchangeName, RoutingKey, false, false,
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			Timestamp:    time.Now(),
			Body:         body,
		})
	if err != nil {
		p.resetLocked()
		return fmt.Errorf("publishing: %w", err)
	}
	acked, err := confirm.WaitContext(ctx)
	if err != nil {
		p.resetLocked()
		return fmt.Errorf("waiting for confirm: %w", err)
	}
	if !acked {
		return ErrNacked
	}
	return nil
}

// Connected reports whether the publisher holds an open channel.
func (p *RabbitMQPublisher) Connected() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ch != nil && !p.ch.IsClosed()
}

func (p *RabbitMQPublisher) resetLocked() {
	if p.conn != nil {
		if err := p.conn.Close(); err != nil && !errors.Is(err, amqp.ErrClosed) {
			p.logger.Warn("closing RabbitMQ connection", "error", err)
		}
	}
	p.conn, p.ch = nil, nil
}

// Close closes the connection.
func (p *RabbitMQPublisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resetLocked()
	return nil
}
