package app

import "github.com/oklog/ulid/v2"

// ULIDGenerator makes prefixed ULID ids (dsp_..., nte_...); ULIDs sort by creation time.
type ULIDGenerator struct{}

// NewDisputeID returns "dsp_" followed by a new ULID.
func (ULIDGenerator) NewDisputeID() string { return "dsp_" + ulid.Make().String() }

// NewNoteID returns "nte_" followed by a new ULID.
func (ULIDGenerator) NewNoteID() string { return "nte_" + ulid.Make().String() }
