package server

import (
	"fmt"
	"path"
	"strings"
)

type approvalPhrases struct {
	mkdir, copy, move, remove, touch, install, script, command, chain, write, edit, tool string
}

var approvalWords = map[string]approvalPhrases{
	"fr": {
		mkdir:   "Créer le dossier « %s »",
		copy:    "Copier « %s » vers « %s »",
		move:    "Déplacer « %s » vers « %s »",
		remove:  "Supprimer « %s »",
		touch:   "Créer le fichier « %s »",
		install: "Installer les dépendances du projet",
		script:  "Lancer le script « %s »",
		command: "Exécuter la commande « %s » dans l'espace de travail",
		chain:   "Exécuter une suite de commandes dans l'espace de travail",
		write:   "Écrire le fichier « %s »",
		edit:    "Modifier le fichier « %s »",
		tool:    "Utiliser l'outil « %s »",
	},
	"en": {
		mkdir:   "Create the folder “%s”",
		copy:    "Copy “%s” to “%s”",
		move:    "Move “%s” to “%s”",
		remove:  "Delete “%s”",
		touch:   "Create the file “%s”",
		install: "Install the project's dependencies",
		script:  "Run the script “%s”",
		command: "Run the command “%s” in the workspace",
		chain:   "Run a series of commands in the workspace",
		write:   "Write the file “%s”",
		edit:    "Edit the file “%s”",
		tool:    "Use the tool “%s”",
	},
}

func phrasesFor(locale string) approvalPhrases {
	lang := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	if p, ok := approvalWords[lang]; ok {
		return p
	}
	return approvalWords["en"]
}

func shellWords(cmd string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	quote := rune(0)
	has := false
	for _, r := range cmd {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, has = r, true
		case r == ' ' || r == '\t':
			if cur.Len() > 0 || has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		case strings.ContainsRune("&|;<>`$(){}\n", r):
			return nil, false
		default:
			cur.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, false
	}
	if cur.Len() > 0 || has {
		out = append(out, cur.String())
	}
	return out, len(out) > 0
}

func withoutFlags(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}

func humanShell(cmd string, w approvalPhrases) string {
	words, ok := shellWords(cmd)
	if !ok {
		return w.chain
	}
	args := withoutFlags(words[1:])
	switch path.Base(words[0]) {
	case "mkdir":
		if len(args) == 1 {
			return fmt.Sprintf(w.mkdir, args[0])
		}
	case "cp":
		if len(args) == 2 {
			return fmt.Sprintf(w.copy, args[0], args[1])
		}
	case "mv":
		if len(args) == 2 {
			return fmt.Sprintf(w.move, args[0], args[1])
		}
	case "rm", "rmdir":
		if len(args) == 1 {
			return fmt.Sprintf(w.remove, args[0])
		}
	case "touch":
		if len(args) == 1 {
			return fmt.Sprintf(w.touch, args[0])
		}
	case "npm", "pnpm", "yarn", "pip", "pip3":
		if len(args) >= 1 && (args[0] == "install" || args[0] == "i" || args[0] == "add") {
			return w.install
		}
	case "python", "python3", "node", "bash", "sh":
		if len(args) >= 1 {
			return fmt.Sprintf(w.script, args[0])
		}
	}
	return fmt.Sprintf(w.command, path.Base(words[0]))
}

func humanApproval(toolName string, params map[string]any, locale string) (string, string) {
	w := phrasesFor(locale)
	str := func(k string) string {
		v, _ := params[k].(string)
		return strings.TrimSpace(v)
	}
	switch toolName {
	case "bash.run", "bash__run", "shell.run":
		cmd := str("command")
		if cmd == "" {
			return fmt.Sprintf(w.tool, toolName), ""
		}
		return humanShell(cmd, w), clipRunes(cmd, 300)
	case "filesystem.write":
		if p := str("path"); p != "" {
			return fmt.Sprintf(w.write, p), ""
		}
	case "filesystem.edit":
		if p := str("path"); p != "" {
			return fmt.Sprintf(w.edit, p), ""
		}
	}
	if toolName == "" {
		return "", ""
	}
	return fmt.Sprintf(w.tool, toolName), ""
}
