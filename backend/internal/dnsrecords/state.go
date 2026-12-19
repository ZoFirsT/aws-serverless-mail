package dnsrecords

// State is what a check found where a record should be.
type State string

// Record states.
const (
	// StateFound: the record is in place.
	StateFound State = "found"
	// StateWaiting: the record is published, and SES has yet to see it.
	StateWaiting State = "waiting"
	// StateMissing: there is no such record.
	StateMissing State = "missing"
	// StateDifferent: another value is published there.
	StateDifferent State = "different"
	// StateDuplicate: there are more records than there may be, such as two
	// SPF records, or the MX records of another mail service next to ours.
	StateDuplicate State = "duplicate"
)

// Key names a record among the records of its domain: type and name.
func (r Record) Key() string { return string(r.Type) + " " + r.Name }
