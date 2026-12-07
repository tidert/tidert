package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// envRef is ${NAME} or ${NAME:-default} in a config file; $${NAME} is written as ${NAME}.
var envRef = regexp.MustCompile(`\$?\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// expandEnvRefs puts environment values into a config file, so a deployment
// keeps its secrets and URLs in the environment and the file holds the rest,
// lists included (issuers, clients), which FLUXRT_* overrides cannot express.
// A reference without a default whose variable is unset or empty stops the
// load: a runtime must not start with an empty issuer or secret. Comment lines
// are left as they are. A value goes in as written: quote the reference in
// YAML ("${NAME}") when the value may hold a colon or a hash.
func expandEnvRefs(raw []byte, lookup func(string) (string, bool)) ([]byte, error) {
	missing := map[string]bool{}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(string(line)), "#") {
			continue
		}
		lines[i] = envRef.ReplaceAllFunc(line, func(m []byte) []byte {
			if bytes.HasPrefix(m, []byte("$$")) {
				return m[1:]
			}
			sub := envRef.FindSubmatch(m)
			if v, ok := lookup(string(sub[1])); ok && v != "" {
				return []byte(v)
			}
			if sub[2] != nil {
				return sub[3]
			}
			missing[string(sub[1])] = true
			return nil
		})
	}
	if len(missing) > 0 {
		names := make([]string, 0, len(missing))
		for n := range missing {
			names = append(names, n)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("config: the file uses ${%s}, which the environment does not set", strings.Join(names, "}, ${"))
	}
	return bytes.Join(lines, nil), nil
}

// expandedFile is a koanf provider for a config file with its environment references put in.
type expandedFile struct{ path string }

func (f expandedFile) ReadBytes() ([]byte, error) {
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	return expandEnvRefs(raw, os.LookupEnv)
}

func (expandedFile) Read() (map[string]any, error) {
	return nil, errors.New("config: expandedFile only reads bytes")
}
