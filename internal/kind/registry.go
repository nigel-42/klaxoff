package kind

import (
	"fmt"
	"sync"
)

var (
	mu       sync.Mutex
	registry = map[string]Kind{}
	order    []string
)

// Register adds a compiled-in kind. Duplicate names panic.
func Register(k Kind) {
	if k == nil || k.Name() == "" {
		panic("kind registration requires a name")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, exists := registry[k.Name()]; exists {
		panic("duplicate kind " + k.Name())
	}
	registry[k.Name()] = k
	order = append(order, k.Name())
}

// Lookup returns a registered kind.
func Lookup(name string) (Kind, bool) {
	mu.Lock()
	defer mu.Unlock()
	k, ok := registry[name]
	return k, ok
}

// All returns registered kinds in registration order.
func All() []Kind {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Kind, 0, len(order))
	for _, name := range order {
		out = append(out, registry[name])
	}
	return out
}

// MustLookup returns a registered kind or an error.
func MustLookup(name string) (Kind, error) {
	k, ok := Lookup(name)
	if !ok {
		return nil, fmt.Errorf("unknown kind %q", name)
	}
	return k, nil
}

// ResetForTest clears the registry. Tests that register kinds should not run
// in parallel with production registration.
func ResetForTest() {
	mu.Lock()
	defer mu.Unlock()
	registry = map[string]Kind{}
	order = nil
}
