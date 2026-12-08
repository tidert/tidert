package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/fluxrt/fluxrt/runtime/internal/application/publicapi"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const publicProjectSecretApp = "__public_project__"

// agentSiteConfig is what a published agent app reads at start (fluxrt.json
// next to its index.html): where the API is and which project it talks to.
type agentSiteConfig struct {
	URL            string `json:"url"`
	PublishableKey string `json:"publishableKey"`
	Agent          string `json:"agent"`
}

func sitePKSecret(projectID string) string { return "site_pk:" + projectID }

// agentProjectOf is the owner's published project that serves the agent, or nil.
func agentProjectOf(ctx context.Context, st *publicapi.Store, owner, agent string) (*models.PublicProject, error) {
	projects, err := st.ListProjects(ctx, owner)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(projects, func(p models.PublicProject) bool {
		return slices.Contains(publicapi.AgentsOf(&p), agent)
	})
	if idx < 0 {
		return nil, nil
	}
	return &projects[idx], nil
}

// prepareAgentSite readies an agent's built app for a public URL: its
// project accepts the site's origin and guests, and the app gets the
// publishable key + API URL it needs, written next to the build. A session that
// is not building an agent (a Craft site) is left untouched.
func (d *Daemon) prepareAgentSite(ctx context.Context, sessionID, userID, distDir, origin string) error {
	wsApp := workspaceAppOf(d.sessionStore, d.sessionPaths, sessionID)
	if wsApp == "" || d.gdb == nil || userID == "" {
		return nil
	}
	st := publicapi.New(d.gdb)
	owner := "user:" + userID
	project, err := agentProjectOf(ctx, st, owner, wsApp)
	if err != nil || project == nil {
		return err
	}

	patch := publicapi.ProjectPatch{}
	if !project.Enabled {
		on := true
		patch.Enabled = &on
	}
	if !publicapi.AllowsOrigin(project, origin) {
		var origins []string
		_ = json.Unmarshal([]byte(project.Origins), &origins)
		origins = append(origins, origin)
		patch.Origins = &origins
	}
	if !publicapi.SettingsOf(project).Guests {
		var settings map[string]any
		_ = json.Unmarshal([]byte(project.Settings), &settings)
		if settings == nil {
			settings = map[string]any{}
		}
		settings["guests"] = true
		raw, _ := json.Marshal(settings)
		rm := json.RawMessage(raw)
		patch.Settings = &rm
	}
	if patch.Enabled != nil || patch.Origins != nil || patch.Settings != nil {
		if _, err := st.UpdateProject(ctx, owner, project.ID, patch); err != nil {
			return fmt.Errorf("open the project to the site: %w", err)
		}
	}

	pk, err := d.sitePublishableKey(ctx, st, owner, userID, project.ID)
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(agentSiteConfig{URL: d.previewBaseURL(), PublishableKey: pk, Agent: wsApp}, "", "  ")
	return os.WriteFile(filepath.Join(distDir, "fluxrt.json"), raw, 0o644)
}

// sitePublishableKey returns the project's site key, creating it once. Keys are
// stored hashed, so the plaintext of this one (publishable: it ships in the
// site anyway) is kept sealed in the owner's secret store to be reused.
func (d *Daemon) sitePublishableKey(ctx context.Context, st *publicapi.Store, owner, userID, projectID string) (string, error) {
	secrets := d.ensureSecretStore()
	if pk, ok := secrets.get(userID, publicProjectSecretApp, sitePKSecret(projectID)); ok && pk != "" {
		if p, kind, err := st.ResolveKey(ctx, pk); err == nil && p != nil && p.ID == projectID && kind == publicapi.KeyPublic {
			return pk, nil
		}
	}
	pk, _, err := st.CreateKey(ctx, owner, projectID, "pk")
	if err != nil {
		return "", fmt.Errorf("create the site key: %w", err)
	}
	secrets.set(userID, publicProjectSecretApp, sitePKSecret(projectID), pk)
	return pk, nil
}
