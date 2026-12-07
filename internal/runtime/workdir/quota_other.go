//go:build !linux

package workdir

import "errors"

func ensureQuota(root, dir string) error {
	return errors.New("workspace quotas need linux")
}
