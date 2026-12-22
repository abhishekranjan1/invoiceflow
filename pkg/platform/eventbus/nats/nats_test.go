package nats

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

func TestStreamConfigs(t *testing.T) {
	want := map[string]string{
		"INVOICE": "invoice.>", "DISPUTE": "dispute.>", "COLLECTIONS": "collections.>",
		"NOTIFICATION": "notification.>", "DLQ": "dlq.>",
	}
	cfgs := StreamConfigs()
	if len(cfgs) != len(want) {
		t.Fatalf("%d streams", len(cfgs))
	}
	for _, c := range cfgs {
		if len(c.Subjects) != 1 || c.Subjects[0] != want[c.Name] {
			t.Errorf("%s subjects = %v", c.Name, c.Subjects)
		}
		if c.Storage != jetstream.FileStorage {
			t.Errorf("%s storage = %v", c.Name, c.Storage)
		}
	}
}

func TestConsumerConfig(t *testing.T) {
	c := ConsumerConfig("collections-invoice", "invoice.paid")
	if c.Durable != "collections-invoice" || c.FilterSubject != "invoice.paid" {
		t.Fatalf("%+v", c)
	}
	if c.AckPolicy != jetstream.AckExplicitPolicy {
		t.Fatal("ack policy is not explicit")
	}
	if c.MaxDeliver != 5 {
		t.Fatalf("MaxDeliver = %d", c.MaxDeliver)
	}
	if c.MaxDeliver != eventbus.DefaultMaxDeliver {
		t.Fatal("differs from the memory bus default")
	}
	if !reflect.DeepEqual(c.BackOff, eventbus.DefaultBackoff) {
		t.Fatalf("BackOff = %v", c.BackOff)
	}
	if c.MaxDeliver <= len(c.BackOff) {
		t.Fatal("the server needs MaxDeliver above the number of backoff steps")
	}
}

func TestSubjectMapping(t *testing.T) {
	cases := map[string]string{
		"invoice.paid": "INVOICE", "invoice.>": "INVOICE", "dispute.opened": "DISPUTE",
		"collections.reminder.send": "COLLECTIONS", "notification.*": "NOTIFICATION", "dlq.invoice.paid": "DLQ",
	}
	for subj, want := range cases {
		if got, ok := StreamForSubject(subj); !ok || got != want {
			t.Errorf("%s -> %q %v, want %s", subj, got, ok, want)
		}
	}
	for _, subj := range []string{"", ">", "unknown.x", "invoices.x"} {
		if got, ok := StreamForSubject(subj); ok {
			t.Errorf("%q mapped to %s", subj, got)
		}
	}
	if DLQSubject("invoice.paid") != "dlq.invoice.paid" {
		t.Fatal("dlq subject")
	}
	// every stream's own subject tree must map back to it
	for _, c := range StreamConfigs() {
		got, ok := StreamForSubject(c.Subjects[0])
		if !ok || got != c.Name {
			t.Errorf("%s maps to %q", c.Subjects[0], got)
		}
	}
}

func TestMessageCarriesIDAndSubject(t *testing.T) {
	env, _ := eventbus.NewEnvelope(context.Background(), nil, "invoice.paid", "src", "invoice.paid", map[string]int{"a": 1})
	m, err := Message(env)
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "invoice.paid" || m.Header.Get("Nats-Msg-Id") != env.ID {
		t.Fatalf("subject=%q id=%q", m.Subject, m.Header.Get("Nats-Msg-Id"))
	}
}

type fakePub struct {
	msgs []*natsgo.Msg
	err  error
}

func (f *fakePub) PublishMsg(_ context.Context, m *natsgo.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.msgs = append(f.msgs, m)
	return &jetstream.PubAck{}, nil
}

func TestPublishWaitsForAckAndReportsFailure(t *testing.T) {
	env, _ := eventbus.NewEnvelope(context.Background(), nil, "invoice.paid", "src", "invoice.paid", nil)
	fp := &fakePub{}
	b := &Bus{pub: fp}
	if err := b.Publish(context.Background(), env); err != nil || len(fp.msgs) != 1 {
		t.Fatalf("err=%v msgs=%d", err, len(fp.msgs))
	}
	fp.err = errors.New("no ack")
	if err := b.Publish(context.Background(), env); err == nil {
		t.Fatal("publish failure hidden")
	}
	bad := env
	bad.Type = ""
	if err := b.Publish(context.Background(), bad); err == nil {
		t.Fatal("invalid envelope accepted")
	}
}

// fakeMsg records the acknowledgement it receives.
type fakeMsg struct {
	data      []byte
	subject   string
	delivered uint64
	calls     []string
}

func (f *fakeMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{NumDelivered: f.delivered}, nil
}
func (f *fakeMsg) Data() []byte           { return f.data }
func (f *fakeMsg) Headers() natsgo.Header { return nil }
func (f *fakeMsg) Subject() string        { return f.subject }
func (f *fakeMsg) Reply() string          { return "" }
func (f *fakeMsg) Ack() error             { f.calls = append(f.calls, "ack"); return nil }
func (f *fakeMsg) DoubleAck(context.Context) error {
	f.calls = append(f.calls, "ack")
	return nil
}
func (f *fakeMsg) Nak() error { f.calls = append(f.calls, "nak"); return nil }
func (f *fakeMsg) NakWithDelay(d time.Duration) error {
	f.calls = append(f.calls, "nak:"+d.String())
	return nil
}
func (f *fakeMsg) InProgress() error { return nil }
func (f *fakeMsg) Term() error       { f.calls = append(f.calls, "term"); return nil }
func (f *fakeMsg) TermWithReason(string) error {
	f.calls = append(f.calls, "term")
	return nil
}

func run(t *testing.T, delivered uint64, hErr error, pub *fakePub) *fakeMsg {
	t.Helper()
	env, _ := eventbus.NewEnvelope(context.Background(), nil, "invoice.paid", "src", "invoice.paid", nil)
	body, _ := jsonMarshal(env)
	m := &fakeMsg{data: body, subject: "invoice.paid", delivered: delivered}
	d := &delivery{
		ctx: context.Background(), pub: pub, durable: "c1", cfg: ConsumerConfig("c1", "invoice.paid"),
		handler: func(context.Context, eventbus.Envelope) error { return hErr },
		log:     discardLogger(),
	}
	d.handle(m)
	return m
}

func TestDeliveryAcksOnSuccess(t *testing.T) {
	m := run(t, 1, nil, &fakePub{})
	if fmt.Sprint(m.calls) != "[ack]" {
		t.Fatalf("calls = %v", m.calls)
	}
}

func TestDeliveryNaksWithConfiguredBackoff(t *testing.T) {
	for n, want := range map[uint64]string{1: "1s", 2: "5s", 3: "15s", 4: "30s"} {
		pub := &fakePub{}
		m := run(t, n, errors.New("boom"), pub)
		if fmt.Sprint(m.calls) != "[nak:"+want+"]" || len(pub.msgs) != 0 {
			t.Fatalf("delivery %d: calls=%v dlq=%d", n, m.calls, len(pub.msgs))
		}
	}
}

func TestDeliveryDeadLettersAtMaxDeliver(t *testing.T) {
	pub := &fakePub{}
	m := run(t, 5, errors.New("boom"), pub)
	if fmt.Sprint(m.calls) != "[term]" || len(pub.msgs) != 1 || pub.msgs[0].Subject != "dlq.invoice.paid" {
		t.Fatalf("calls=%v dlq=%v", m.calls, pub.msgs)
	}
	if pub.msgs[0].Header.Get("X-Deliveries") != "5" || pub.msgs[0].Header.Get("X-Error") != "boom" {
		t.Fatalf("headers = %v", pub.msgs[0].Header)
	}
}

func TestDeliveryTerminalGoesStraightToDLQ(t *testing.T) {
	pub := &fakePub{}
	m := run(t, 1, fmt.Errorf("bad: %w", eventbus.ErrTerminal), pub)
	if fmt.Sprint(m.calls) != "[term]" || len(pub.msgs) != 1 {
		t.Fatalf("calls=%v dlq=%d", m.calls, len(pub.msgs))
	}
}

func TestDeliveryKeepsMessageWhenDLQFails(t *testing.T) {
	m := run(t, 5, errors.New("boom"), &fakePub{err: errors.New("dlq down")})
	if fmt.Sprint(m.calls) != "[nak:30s]" {
		t.Fatalf("calls = %v", m.calls)
	}
}

func TestDeliveryBadJSONIsDeadLettered(t *testing.T) {
	pub := &fakePub{}
	m := &fakeMsg{data: []byte("{nope"), subject: "invoice.paid", delivered: 1}
	d := &delivery{ctx: context.Background(), pub: pub, durable: "c1", cfg: ConsumerConfig("c1", "invoice.paid"),
		handler: func(context.Context, eventbus.Envelope) error { t.Fatal("handler ran"); return nil }, log: discardLogger()}
	d.handle(m)
	if fmt.Sprint(m.calls) != "[term]" || len(pub.msgs) != 1 || pub.msgs[0].Subject != "dlq.invoice.paid" {
		t.Fatalf("calls=%v dlq=%v", m.calls, pub.msgs)
	}
}

func TestDeliveryPanicIsAnError(t *testing.T) {
	m := &fakeMsg{subject: "invoice.paid", delivered: 1}
	env, _ := eventbus.NewEnvelope(context.Background(), nil, "invoice.paid", "src", "invoice.paid", nil)
	m.data, _ = jsonMarshal(env)
	d := &delivery{ctx: context.Background(), pub: &fakePub{}, durable: "c1", cfg: ConsumerConfig("c1", "invoice.paid"),
		handler: func(context.Context, eventbus.Envelope) error { panic("x") }, log: discardLogger()}
	d.handle(m)
	if fmt.Sprint(m.calls) != "[nak:1s]" {
		t.Fatalf("calls = %v", m.calls)
	}
}

func TestSubscribeRejectsUnknownSubject(t *testing.T) {
	b := &Bus{}
	h := func(context.Context, eventbus.Envelope) error { return nil }
	if err := b.Subscribe(context.Background(), "nothing.here", "d", h); err == nil {
		t.Fatal("unknown stream accepted")
	}
	if err := b.Subscribe(context.Background(), "invoice.>", "", h); err == nil {
		t.Fatal("empty durable accepted")
	}
}

func TestToUint64ClampsNegativeCounts(t *testing.T) {
	if toUint64(-3) != 0 || toUint64(0) != 0 || toUint64(5) != 5 {
		t.Fatalf("toUint64: got %d %d %d", toUint64(-3), toUint64(0), toUint64(5))
	}
}
