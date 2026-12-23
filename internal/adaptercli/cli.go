// Package adaptercli registers adapter-owned CLI commands. Core dispatches
// by direction, adapter name, and command name without knowing adapter
// schemas or command implementations.
package adaptercli

import (
	"io"
	"sync"
)

const (
	DirectionInfluent = "influent"
	DirectionEffluent = "effluent"
)

// Command runs one adapter CLI command.
type Command func(args []string, stdout, stderr io.Writer) int

type key struct {
	direction string
	adapter   string
	command   string
}

var (
	mu       sync.Mutex
	commands = map[key]Command{}
)

// Register adds an adapter CLI command. Adapter files call this from init().
func Register(direction, adapter, command string, fn Command) {
	mu.Lock()
	defer mu.Unlock()
	commands[key{direction: direction, adapter: adapter, command: command}] = fn
}

// Lookup returns a registered adapter CLI command.
func Lookup(direction, adapter, command string) (Command, bool) {
	mu.Lock()
	defer mu.Unlock()
	fn, ok := commands[key{direction: direction, adapter: adapter, command: command}]
	return fn, ok
}

// IsDirection reports whether name is an adapter CLI direction.
func IsDirection(name string) bool {
	return name == DirectionInfluent || name == DirectionEffluent
}
