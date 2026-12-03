// Package consumer reads ingestion events from RabbitMQ and hands them to a Handler.
package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/uigs/pkg/models"
)

const (
	// Exchange, Queue and RoutingKey must match what the ingestion service declares.
	Exchange   = "identity.events"
	Queue      = "graph.engine.queue"
	RoutingKey = "identity.new"
	// DeadLetterQueue holds events that failed permanently or ran out of retries.
	DeadLetterQueue = "graph.engine.dlq"

	retryHeader = "x-uigs-retries"
)

// Handler processes one event. Errors wrapping a permanent error are not retried.
type Handler interface {
	Handle(ctx context.Context, msg models.QueueMessage) error
}

// Config tunes the consumer.
type Config struct {
	URL        string
	Prefetch   int
	MaxRetries int
}

// Consumer owns one AMQP connection and processes deliveries sequentially,
// so two events for the same user never race on conflict detection.
type Consumer struct {
	cfg       Config
	handler   Handler
	permanent func(error) bool
	logger    *slog.Logger

	mu   sync.Mutex
	conn *amqp.Connection // nil while disconnected; shared by Run and Drain
}

// ErrNotConnected is returned by Drain while the broker connection is down.
var ErrNotConnected = errors.New("not connected to rabbitmq")

// New builds a consumer. isPermanent decides which handler errors skip retries.
func New(cfg Config, h Handler, isPermanent func(error) bool, logger *slog.Logger) *Consumer {
	if cfg.Prefetch <= 0 {
		cfg.Prefetch = 10
	}
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 3
	}
	return &Consumer{cfg: cfg, handler: h, permanent: isPermanent, logger: logger}
}

// Connected reports whether the consumer currently holds a live connection.
func (c *Consumer) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil && !c.conn.IsClosed()
}

// Run consumes until ctx is cancelled, reconnecting with backoff when the broker drops.
func (c *Consumer) Run(ctx context.Context) error {
	backoff := time.Second
	for {
		err := c.runOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		c.logger.Error("consumer stopped, reconnecting", "error", err, "backoff", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (c *Consumer) runOnce(ctx context.Context) error {
	conn, err := amqp.Dial(c.cfg.URL) // amqps:// URLs get TLS automatically
	if err != nil {
		return fmt.Errorf("dialing rabbitmq: %w", err)
	}
	defer conn.Close()

	ch, err := c.channel(conn)
	if err != nil {
		return err
	}
	c.setConn(conn)
	defer c.setConn(nil)

	deliveries, err := ch.ConsumeWithContext(ctx, Queue, "graph-engine", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("starting consume: %w", err)
	}
	c.logger.Info("consuming", "queue", Queue)

	closed := conn.NotifyClose(make(chan *amqp.Error, 1))
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case amqpErr := <-closed:
			return fmt.Errorf("connection closed: %v", amqpErr)
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("delivery channel closed")
			}
			c.process(ctx, ch, d)
		}
	}
}

// Drain processes up to max messages that are already waiting, then returns.
// It opens a channel on the existing connection: channels are cheap, while
// connections are capped on hosted brokers (20 on CloudAMQP's free plan).
func (c *Consumer) Drain(ctx context.Context, max int) (int, error) {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil || conn.IsClosed() {
		return 0, ErrNotConnected
	}

	ch, err := c.channel(conn)
	if err != nil {
		return 0, err
	}
	defer ch.Close()

	processed := 0
	for processed < max {
		d, ok, err := ch.Get(Queue, false)
		if err != nil {
			return processed, fmt.Errorf("getting message: %w", err)
		}
		if !ok {
			break
		}
		c.process(ctx, ch, d)
		processed++
	}
	return processed, nil
}

func (c *Consumer) channel(conn *amqp.Connection) (*amqp.Channel, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("opening channel: %w", err)
	}
	if err := declareTopology(ch, c.cfg.Prefetch); err != nil {
		ch.Close()
		return nil, err
	}
	return ch, nil
}

func declareTopology(ch *amqp.Channel, prefetch int) error {
	if err := ch.Qos(prefetch, 0, false); err != nil {
		return fmt.Errorf("setting qos: %w", err)
	}
	if err := ch.ExchangeDeclare(Exchange, "fanout", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declaring exchange: %w", err)
	}
	for _, q := range []string{Queue, DeadLetterQueue} {
		if _, err := ch.QueueDeclare(q, true, false, false, false, nil); err != nil {
			return fmt.Errorf("declaring queue %s: %w", q, err)
		}
	}
	if err := ch.QueueBind(Queue, RoutingKey, Exchange, false, nil); err != nil {
		return fmt.Errorf("binding queue: %w", err)
	}
	return nil
}

func (c *Consumer) setConn(conn *amqp.Connection) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn = conn
}

// process always settles the delivery: ack on success, otherwise republish
// for retry or to the DLQ and then ack, so nothing is redelivered in a hot loop.
func (c *Consumer) process(ctx context.Context, ch *amqp.Channel, d amqp.Delivery) {
	var msg models.QueueMessage
	err := json.Unmarshal(d.Body, &msg)
	if err == nil {
		err = c.handler.Handle(ctx, msg)
	}
	if err == nil {
		c.settle(d, d.Ack(false))
		return
	}

	retries := retryCount(d.Headers)
	permanent := c.permanent(err) || isDecodeError(err)
	log := c.logger.With("event_id", msg.EventID, "error", err, "retries", retries)

	target := routeFailure(permanent, retries, c.cfg.MaxRetries)
	if target == DeadLetterQueue {
		log.Error("dead-lettering event", "permanent", permanent)
	} else {
		delay := retryDelay(retries)
		log.Warn("retrying event", "delay", delay)
		// Blocking here is deliberate: processing is sequential, and a transient
		// Neo4j failure would fail the next events too.
		select {
		case <-ctx.Done():
			c.settle(d, d.Nack(false, true))
			return
		case <-time.After(delay):
		}
	}

	headers := amqp.Table{retryHeader: int32(retries + 1), "x-uigs-last-error": err.Error()}
	pubErr := ch.PublishWithContext(ctx, "", target, false, false, amqp.Publishing{
		ContentType:  d.ContentType,
		DeliveryMode: amqp.Persistent,
		Headers:      headers,
		Body:         d.Body,
	})
	if pubErr != nil {
		// Could not park it anywhere: requeue the original rather than lose it.
		log.Error("republish failed, requeueing original", "publish_error", pubErr)
		c.settle(d, d.Nack(false, true))
		return
	}
	c.settle(d, d.Ack(false))
}

func (c *Consumer) settle(d amqp.Delivery, err error) {
	if err != nil {
		c.logger.Error("settling delivery", "delivery_tag", d.DeliveryTag, "error", err)
	}
}

// routeFailure picks where a failed event goes next.
func routeFailure(permanent bool, retries, maxRetries int) string {
	if permanent || retries >= maxRetries {
		return DeadLetterQueue
	}
	return Queue
}

// retryDelay backs off 1s, 2s, 4s... capped at 30s.
func retryDelay(retries int) time.Duration {
	if retries >= 5 {
		return 30 * time.Second
	}
	return min(time.Duration(1<<retries)*time.Second, 30*time.Second)
}

func retryCount(h amqp.Table) int {
	switch v := h[retryHeader].(type) {
	case int32:
		return int(v)
	case int64:
		return int(v)
	case int:
		return v
	default:
		return 0
	}
}

func isDecodeError(err error) bool {
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &syntaxErr) || errors.As(err, &typeErr)
}
