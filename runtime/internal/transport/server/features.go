package server

import (
	"fmt"
	"log/slog"

	"github.com/tidert/tidert/runtime/pkg/feature"
)

func configureFeatures(settings map[string]bool, logger *slog.Logger) error {
	warnings, err := feature.Configure(settings)
	if err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	for _, w := range warnings {
		logger.Warn("features: " + w)
	}
	var on []string
	for _, st := range feature.List() {
		if st.Enabled && st.Stage != feature.Stable {
			on = append(on, st.Name+" ("+string(st.Stage)+")")
		}
	}
	if len(on) > 0 {
		logger.Info("features turned on that are not stable", "features", on)
	}
	return nil
}
