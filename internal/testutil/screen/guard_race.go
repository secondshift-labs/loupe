//go:build race

package screen

import "time"

// guard only turns a hung test into a failure that shows the screen; nothing waits for it to pass. The race detector
// slows a program several times over, and a redraw of a large screen with it.
const guard = 60 * time.Second
