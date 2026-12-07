package server

import "os"

type daemonAppSecrets struct {
	store *secretStore
}

func (d daemonAppSecrets) Get(appID, key string) (string, bool) {
	if d.store != nil {
		if v, ok := d.store.getAny(appID, key); ok && v != "" && v != secretSentinel {
			return v, true
		}
	}
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v, true
	}
	return "", false
}

// GetForUser resolves only this user's own secret (no getAny) plus process env.
// Used on the turn path so one user's agent never resolves {{secret.X}} to
// another user's stored credential.
func (d daemonAppSecrets) GetForUser(userID, appID, key string) (string, bool) {
	if d.store != nil && userID != "" {
		if v, ok := d.store.get(userID, appID, key); ok && v != "" && v != secretSentinel {
			return v, true
		}
	}
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v, true
	}
	return "", false
}
