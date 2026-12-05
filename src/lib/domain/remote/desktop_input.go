package remote

// DesktopInputEvent is a local input event. The encrypted writer assigns the
// provider sequence only when it sends the event.
type DesktopInputEvent struct {
	Kind     string  `json:"kind"`
	HIDUsage uint8   `json:"hid_usage,omitempty"`
	X        float64 `json:"x,omitempty"`
	Y        float64 `json:"y,omitempty"`
	Button   uint8   `json:"button,omitempty"`
	Down     bool    `json:"down,omitempty"`
	ScrollX  int16   `json:"scroll_x,omitempty"`
	ScrollY  int16   `json:"scroll_y,omitempty"`
}
