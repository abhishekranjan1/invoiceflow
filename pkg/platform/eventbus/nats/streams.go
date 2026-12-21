// Package nats is the NATS JetStream implementation of eventbus.Publisher and eventbus.Subscriber.
package nats

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Stream names.
const (
	StreamInvoice      = "INVOICE"
	StreamDispute      = "DISPUTE"
	StreamCollections  = "COLLECTIONS"
	StreamNotification = "NOTIFICATION"
	StreamDLQ          = "DLQ"
)

// DLQPrefix is put before the original subject to build the dead-letter subject.
const DLQPrefix = "dlq."

// duplicateWindow is how long the broker remembers Nats-Msg-Id values (relay retries land here).
const duplicateWindow = 2 * time.Minute

// streamSubjects maps each stream to the subjects it stores, in a fixed order.
var streamSubjects = []struct {
	name    string
	subject string
}{
	{StreamInvoice, "invoice.>"},
	{StreamDispute, "dispute.>"},
	{StreamCollections, "collections.>"},
	{StreamNotification, "notification.>"},
	{StreamDLQ, "dlq.>"},
}

// StreamConfigs returns the five stream definitions: file storage, one subject tree each.
func StreamConfigs() []jetstream.StreamConfig {
	out := make([]jetstream.StreamConfig, 0, len(streamSubjects))
	for _, s := range streamSubjects {
		out = append(out, jetstream.StreamConfig{
			Name:       s.name,
			Subjects:   []string{s.subject},
			Storage:    jetstream.FileStorage,
			Retention:  jetstream.LimitsPolicy,
			Duplicates: duplicateWindow,
		})
	}
	return out
}

// StreamForSubject returns the stream that stores subject (a pattern may end in * or >),
// decided by the first token. The DLQ stream is not returned for consumers' own subjects.
func StreamForSubject(subject string) (string, bool) {
	first, _, _ := strings.Cut(subject, ".")
	for _, s := range streamSubjects {
		if strings.TrimSuffix(s.subject, ".>") == first {
			return s.name, true
		}
	}
	return "", false
}

// DLQSubject is where a message that was given up on is copied: dlq.<subject>.
func DLQSubject(subject string) string { return DLQPrefix + subject }

// ConsumerConfig is the durable consumer for subject: explicit acknowledgement, at most five
// deliveries, redelivery delays of 1s, 5s, 15s and 30s.
func ConsumerConfig(durable, subject string) jetstream.ConsumerConfig {
	return jetstream.ConsumerConfig{
		Durable:       durable,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,

		MaxDeliver: 5,

		BackOff: []time.Duration{time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second},
	}
}

// EnsureStreams creates the streams, or brings existing ones up to date.
func EnsureStreams(ctx context.Context, js jetstream.JetStream) error {
	for _, cfg := range StreamConfigs() {
		if _, err := js.CreateOrUpdateStream(ctx, cfg); err != nil {
			return fmt.Errorf("nats: ensure stream %s: %w", cfg.Name, err)
		}
	}
	return nil
}
