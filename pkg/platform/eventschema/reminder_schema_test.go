package eventschema

import (
	"fmt"
	"testing"
)

const validSend = `{"command_id":"c1","invoice_id":"inv_1","invoice_number":"INV-0001","customer_id":"cus_1","customer_name":"Acme Ltd","customer_email":"ap@acme.test","step":%d,"amount_due":{"amount":125000,"currency":"USD"},"due_date":"2026-12-01","days_overdue":7}`

func TestSendReminder(t *testing.T) {
	for _, step := range []int{1, 2, 3} {
		if err := Validate("send-reminder.v1", []byte(fmt.Sprintf(validSend, step))); err != nil {
			t.Errorf("step %d rejected: %v", step, err)
		}
	}
	for _, step := range []int{0, 4} {
		t.Run(fmt.Sprintf("bad step %d", step), func(t *testing.T) {
			wantInvalid(t, Validate("send-reminder.v1", []byte(fmt.Sprintf(validSend, step))), CodeInvalidPayload, "step")
		})
	}
	good := fmt.Sprintf(validSend, 1)
	wantInvalid(t, Validate("send-reminder.v1", []byte(good[:len(good)-1]+`,"x":1}`)), CodeInvalidPayload, "x")
	wantInvalid(t, Validate("send-reminder.v1", []byte(`{"command_id":"c1","invoice_id":"i","invoice_number":"n","customer_id":"c","customer_name":"n","step":1,"amount_due":{"amount":1,"currency":"USD"},"due_date":"2026-12-01","days_overdue":0}`)), CodeInvalidPayload, "customer_email")
	wantInvalid(t, Validate("send-reminder.v1", []byte(`{"command_id":"c1","invoice_id":"i","invoice_number":"n","customer_id":"c","customer_name":"n","customer_email":"e","step":1,"amount_due":{"amount":1,"currency":"USD"},"due_date":"2026-12-01","days_overdue":-1}`)), CodeInvalidPayload, "days_overdue")
}

func TestReminderDelivered(t *testing.T) {
	const ok = `{"command_id":"c1","invoice_id":"inv_1","step":2,"delivered_at":"2026-12-20T10:00:00Z"}`
	if err := Validate("reminder.delivered.v1", []byte(ok)); err != nil {
		t.Fatalf("valid rejected: %v", err)
	}
	wantInvalid(t, Validate("reminder.delivered.v1", []byte(`{"command_id":"c1","invoice_id":"i","step":0,"delivered_at":"2026-12-20T10:00:00Z"}`)), CodeInvalidPayload, "step")
	wantInvalid(t, Validate("reminder.delivered.v1", []byte(`{"command_id":"c1","invoice_id":"i","step":4,"delivered_at":"2026-12-20T10:00:00Z"}`)), CodeInvalidPayload, "step")
	wantInvalid(t, Validate("reminder.delivered.v1", []byte(ok[:len(ok)-1]+`,"x":1}`)), CodeInvalidPayload, "x")
	wantInvalid(t, Validate("reminder.delivered.v1", []byte(`{"command_id":"c1","invoice_id":"i","step":1}`)), CodeInvalidPayload, "delivered_at")
}

func TestReminderFailed(t *testing.T) {
	const ok = `{"command_id":"c1","invoice_id":"inv_1","step":3,"reason":"smtp refused","retryable":true}`
	if err := Validate("reminder.failed.v1", []byte(ok)); err != nil {
		t.Fatalf("valid rejected: %v", err)
	}
	wantInvalid(t, Validate("reminder.failed.v1", []byte(`{"command_id":"c1","invoice_id":"i","step":0,"reason":"r","retryable":false}`)), CodeInvalidPayload, "step")
	wantInvalid(t, Validate("reminder.failed.v1", []byte(`{"command_id":"c1","invoice_id":"i","step":4,"reason":"r","retryable":false}`)), CodeInvalidPayload, "step")
	wantInvalid(t, Validate("reminder.failed.v1", []byte(ok[:len(ok)-1]+`,"x":1}`)), CodeInvalidPayload, "x")
	wantInvalid(t, Validate("reminder.failed.v1", []byte(`{"command_id":"c1","invoice_id":"i","step":1,"reason":"r"}`)), CodeInvalidPayload, "retryable")
}
