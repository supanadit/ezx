package scriptengine

import "strings"

// DeliverLines invokes fn once per non-empty line, best-effort via TryInvoker:
// a busy or unparked engine skips the remaining lines instead of blocking.
func DeliverLines(inv Invoker, fn any, out string) {
	if inv == nil || fn == nil || out == "" {
		return
	}
	try, ok := inv.(TryInvoker)
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		if ok {
			if _, err := try.TryCall(fn, line); err != nil {
				return
			}
			continue
		}
		_, _ = inv.Call(fn, line)
	}
}
