package live

import (
	"os"
	"strconv"
	"strings"
)

func InstanceKey() string {
	name := strings.TrimSpace(os.Getenv("TIDE_INSTANCE_ID"))
	if name == "" {
		if hn, err := os.Hostname(); err == nil && hn != "" {
			name = hn
		} else {
			name = "unknown"
		}
	}
	return name + "/" + strconv.Itoa(os.Getpid())
}
