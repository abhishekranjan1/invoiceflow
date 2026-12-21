package nats

import (
	"encoding/json"
	"io"
	"log/slog"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
