// Package events embeds the JSON Schemas of every event the services publish.
package events

import "embed"

// FS holds envelope.schema.json and one <type>.v<N>.json per event type.
//
//go:embed *.json
var FS embed.FS
