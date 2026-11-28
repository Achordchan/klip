//go:build darwin

package main

import (
	"math"
	"sync"
	"time"

	"github.com/ebitengine/purego"
)

var (
	idleOnce  sync.Once
	idleSince func(state int32, eventType uint32) float64
)

// systemIdle is how long the user has touched neither mouse nor keyboard
// (CGEventSourceSecondsSinceLastEventType over the session, any input). When
// it cannot be told it is 0: the user is taken to be there, and no update
// quits Klip under their hands.
func systemIdle() time.Duration {
	idleOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&idleSince, cg, "CGEventSourceSecondsSinceLastEventType")
	})
	if idleSince == nil {
		return 0
	}
	const combinedSessionState, anyInput = 0, 0xFFFFFFFF
	s := idleSince(combinedSessionState, anyInput)
	if math.IsNaN(s) || s < 0 || s > 365*24*3600 {
		return 0
	}
	return time.Duration(s * float64(time.Second))
}
