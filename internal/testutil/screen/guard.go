//go:build !race

package screen

import "time"

// guard only turns a hung test into a failure that shows the screen; nothing waits for it to pass.
const guard = 10 * time.Second
