package health

import "time"

// StrapAuthInfo is one decoded authorization-info probe entry. Nil fields are
// values the reply did not establish.
type StrapAuthInfo struct {
	EntryIndex              int
	ReceivedAt              time.Time
	Status                  int
	Version                 *int
	APILevel                *int
	AllowLocalBinding       *int
	SupportsPrepareBind     *int
	BoundAppIDs             []int
	SupportsDeviceReady     *int
	NewBindingProcedure     *int
	UnbindToSystemCleanPage *int
	Raw                     []byte
}

// StrapConnectionSize is one decoded connection-size probe entry.
type StrapConnectionSize struct {
	EntryIndex int
	ReceivedAt time.Time
	N          int
	Raw        []byte
}
