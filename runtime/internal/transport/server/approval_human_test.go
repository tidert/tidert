package server

import "testing"

func TestHumanApproval_SpeaksPlainlyInTheUsersLanguage(t *testing.T) {
	cases := []struct {
		tool, cmd, locale, want string
	}{
		{"bash.run", `mkdir -p "Projets/Affiche prix baguette/Code"`, "fr", "Créer le dossier « Projets/Affiche prix baguette/Code »"},
		{"bash.run", `mkdir -p "Projets/Affiche prix baguette/Code"`, "en-US", "Create the folder “Projets/Affiche prix baguette/Code”"},
		{"bash.run", `cp "a.html" "Livrables/b.html"`, "fr", "Copier « a.html » vers « Livrables/b.html »"},
		{"bash.run", `rm -rf build`, "fr", "Supprimer « build »"},
		{"bash.run", `npm install`, "fr", "Installer les dépendances du projet"},
		{"bash.run", `cat a.txt && awk '{print NF}' a.txt`, "fr", "Exécuter une suite de commandes dans l'espace de travail"},
		{"bash.run", `ls -la`, "de", "Run the command “ls” in the workspace"},
	}
	for _, c := range cases {
		got, detail := humanApproval(c.tool, map[string]any{"command": c.cmd}, c.locale)
		if got != c.want {
			t.Errorf("%q (%s) → %q, want %q", c.cmd, c.locale, got, c.want)
		}
		if detail != c.cmd {
			t.Errorf("the exact command stays available as the detail, got %q", detail)
		}
	}
	if got, _ := humanApproval("filesystem.write", map[string]any{"path": "Notes/menu.md"}, "fr"); got != "Écrire le fichier « Notes/menu.md »" {
		t.Errorf("write → %q", got)
	}
}
