package domain

// Notes live on the Dispute as []Note; this file keeps the note-only helpers.

// NoteCount is how many notes the dispute carries.
func (d *Dispute) NoteCount() int { return len(d.Notes) }
