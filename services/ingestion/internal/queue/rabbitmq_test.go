package queue

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestNewPublisherRejectsMalformedURL(t *testing.T) {
	if _, err := NewRabbitMQPublisher("http://broker:5672/", discard); err == nil {
		t.Fatal("want an error for a non-AMQP URL")
	}
}

// The outbox holds events while the broker is away, so startup must not need it.
func TestNewPublisherStartsWithoutBroker(t *testing.T) {
	p, err := NewRabbitMQPublisher("amqp://guest:guest@127.0.0.1:1/", discard)
	if err != nil {
		t.Fatalf("NewRabbitMQPublisher: %v", err)
	}
	defer p.Close()

	if p.Connected() {
		t.Error("Connected() = true with no broker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Ping(ctx); err == nil {
		t.Error("Ping succeeded with no broker")
	}
	if err := p.Publish(ctx, []byte(`{}`)); err == nil {
		t.Error("Publish succeeded with no broker")
	}
}
