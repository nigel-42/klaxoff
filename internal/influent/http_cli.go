package influent

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/nigel-42/klaxoff/internal/adaptercli"
)

func init() {
	adaptercli.Register(adaptercli.DirectionInfluent, httpAdapterName, "keygen", runHTTPKeygen)
}

type sourceFlags []string

func (s *sourceFlags) String() string {
	if s == nil {
		return ""
	}
	return strings.Join(*s, ",")
}

func (s *sourceFlags) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("source is required")
	}
	*s = append(*s, value)
	return nil
}

func runHTTPKeygen(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("klaxoff influent http keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var sources sourceFlags
	fs.Var(&sources, "source", "allowed notice source for the generated API key")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if len(sources) == 0 {
		fmt.Fprintln(stderr, "klaxoff: keygen requires at least one --source")
		return 1
	}

	plaintext, entry, err := GenerateAPIKey(sources)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "key: %s\n", plaintext)
	fmt.Fprintf(stdout, "entry: %s\n", raw)
	return 0
}
