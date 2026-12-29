package recall

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// ExactCodeAnalyzer tokenizes passages for high-precision lexical, morphological,
// and code-identifier matching across French, English, and source code.
func ExactCodeAnalyzer() Analyzer {
	return AnalyzerFunc(func(s string) []string {
		return analyzeText(s, false)
	})
}

// SemanticConceptAnalyzer tokenizes passages and expands human paraphrases,
// technical units, and bilingual FR/EN expressions into shared latent concept
// tokens (@c_*) so meaning-based queries retrieve passages with zero shared
// surface words.
func SemanticConceptAnalyzer() Analyzer {
	return AnalyzerFunc(func(s string) []string {
		return analyzeText(s, true)
	})
}

func foldRune(r rune) rune {
	r = unicode.ToLower(r)
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å':
		return 'a'
	case 'ç':
		return 'c'
	case 'è', 'é', 'ê', 'ë':
		return 'e'
	case 'ì', 'í', 'î', 'ï':
		return 'i'
	case 'ñ':
		return 'n'
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø':
		return 'o'
	case 'ù', 'ú', 'û', 'ü':
		return 'u'
	case 'ý', 'ÿ':
		return 'y'
	}
	return r
}

func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isCompoundConnector(r rune) bool {
	return r == '.' || r == '-' || r == '_'
}

func hasASCIILetter(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'a' && s[i] <= 'z' {
			return true
		}
	}
	return false
}

// scanTokens extracts folded tokens, camelCase / letter-digit sub-parts, and
// compound domain/header/code identifiers (such as tidert.com, digitorn.ai,
// api.nzela.dev, x-title, mcp-routes.ts) in one linear pass.
func scanTokens(s string) []string {
	if s == "" {
		return nil
	}
	out := make([]string, 0, 28)
	var full strings.Builder
	var sub strings.Builder
	var compound strings.Builder
	var subs []string
	compoundParts := 0
	prevClass := 0 // 0=none, 1=lower, 2=upper, 3=digit

	flushSub := func() {
		if sub.Len() > 0 {
			subs = append(subs, sub.String())
			sub.Reset()
		}
	}
	flushFull := func() {
		if full.Len() == 0 {
			return
		}
		flushSub()
		whole := full.String()
		out = append(out, whole)
		if len(subs) > 1 {
			for _, p := range subs {
				if len(p) >= 2 && p != whole {
					out = append(out, p)
				}
			}
		}
		compound.WriteString(whole)
		compoundParts++
		full.Reset()
		subs = subs[:0]
		prevClass = 0
	}
	flushCompound := func() {
		if compoundParts >= 2 && compound.Len() <= 64 {
			comp := compound.String()
			out = append(out, comp)
			// For multi-level hostnames like api.nzela.dev or www.tidert.com,
			// also emit the base two-label domain (nzela.dev, tidert.com).
			if strings.Count(comp, ".") >= 2 && !strings.ContainsAny(comp, "-_") {
				lastDot := strings.LastIndexByte(comp, '.')
				if lastDot > 0 {
					prevDot := strings.LastIndexByte(comp[:lastDot], '.')
					if prevDot >= 0 {
						base := comp[prevDot+1:]
						if len(base) >= 4 && hasASCIILetter(base) {
							out = append(out, base)
						}
					}
				}
			}
		}
		compound.Reset()
		compoundParts = 0
	}

	for i, r := range s {
		if !isTokenRune(r) {
			flushFull()
			if isCompoundConnector(r) && compound.Len() > 0 {
				next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
				if next != utf8.RuneError && isTokenRune(next) {
					compound.WriteRune(r)
					continue
				}
			}
			flushCompound()
			continue
		}
		cls := 1
		if unicode.IsDigit(r) {
			cls = 3
		} else if unicode.IsUpper(r) {
			cls = 2
		}
		if prevClass != 0 {
			// Split camelCase (lower -> upper) and letter <-> digit transitions (nvme0 -> nvme, 0; 10G -> 10, g).
			if (prevClass == 1 && cls == 2) || (prevClass == 3 && cls != 3) || (prevClass != 3 && cls == 3) {
				flushSub()
			}
		}
		fr := foldRune(r)
		full.WriteRune(fr)
		sub.WriteRune(fr)
		prevClass = cls
	}
	flushFull()
	flushCompound()
	return out
}

func isASCIIVowel(b byte) bool {
	return b == 'a' || b == 'e' || b == 'i' || b == 'o' || b == 'u'
}

func hasASCIIVowel(s string) bool {
	for i := 0; i < len(s); i++ {
		if isASCIIVowel(s[i]) || s[i] == 'y' {
			return true
		}
	}
	return false
}

func needsSilentERestoration(stem string) bool {
	n := len(stem)
	if n < 3 || strings.HasSuffix(stem, "e") {
		return false
	}
	if n == 3 {
		// 3-letter CVC bases from 5/6-letter silent-e verbs (mov->move, liv->live, cod->code, mak->make, hik->hike).
		return !isASCIIVowel(stem[0]) && isASCIIVowel(stem[1]) && !isASCIIVowel(stem[2]) &&
			stem[2] != 'w' && stem[2] != 'x' && stem[2] != 'y'
	}
	for _, suf := range []string{"at", "ur", "ir", "iv", "ar", "su", "lu", "ud", "os", "iz", "is"} {
		if strings.HasSuffix(stem, suf) {
			return true
		}
	}
	return false
}

var protectedShortS = map[string]struct{}{
	"mars": {}, "hors": {}, "vers": {}, "dans": {}, "sans": {}, "lard": {},
	"news": {}, "lens": {}, "ours": {}, "hers": {}, "less": {}, "pass": {}, "loss": {}, "boss": {}, "miss": {},
}

func collapseDoubleConsonant(base string) string {
	n := len(base)
	if n < 3 {
		return base
	}
	c := base[n-1]
	if c != base[n-2] || isASCIIVowel(c) {
		return base
	}
	if c == 'l' || c == 's' || c == 'z' || c == 'f' {
		return base
	}
	return base[:n-1]
}

func stemFREN(w string) string {
	n := len(w)
	if n <= 3 {
		return w
	}
	// Do not stem pure numbers, alphanumeric codes with digits, or compound domains/identifiers.
	for i := 0; i < n; i++ {
		c := w[i]
		if (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_' {
			return w
		}
	}
	// Safe 4-letter plural -s stripping (e.g. kids->kid, pets->pet, bugs->bug, logs->log, keys->key, days->day)
	// while protecting French/English words ending in vowel+s (mois, fois, bois, avis, gris, plus, thus, bias).
	if n == 4 && w[3] == 's' {
		if _, skip := protectedShortS[w]; !skip && !isASCIIVowel(w[2]) {
			return w[:3]
		}
		return w
	}
	if n <= 4 {
		return w
	}
	for _, suf := range []string{
		"issements", "issement", "isations", "isation", "ifications", "ification",
		"atrices", "atrice", "ateurs", "ateur", "ements", "ement", "ations", "ation",
		"ences", "ence", "ances", "ance", "ivites", "ivite", "elles", "elle",
		"euses", "euse", "iques", "ique", "ieres", "iere",
		"ingly", "edly", "ness", "able", "ible", "ings",
		"ments", "ment",
		"ages", "age", "eurs", "eur", "ants", "ant", "ents", "ent",
		"aux", "eux", "ees", "ing", "ies", "ied",
		"er", "ir", "ed", "es", "ly", "ee", "s", "x",
	} {
		minBase := 4
		if suf == "ment" || suf == "ments" {
			// Avoid false English noun stems like movement -> move, apartment -> apart, comment -> com.
			minBase = 5
		} else if suf == "ed" || suf == "ing" {
			// Support 5-6 letter CVCe / doubled verbs (moved/moving -> move, coded/coding -> code, making -> make).
			minBase = 3
		}
		if strings.HasSuffix(w, suf) && n-len(suf) >= minBase {
			base := w[:n-len(suf)]
			switch suf {
			case "ies", "ied":
				return base + "y"
			case "aux":
				return base + "al"
			case "ed", "ing":
				if suf == "ed" && strings.HasSuffix(w, "eed") {
					return w
				}
				if !hasASCIIVowel(base) {
					return w
				}
				base = collapseDoubleConsonant(base)
				return base
			case "s":
				if strings.HasSuffix(base, "s") {
					return w
				}
			}
			return base
		}
	}
	return w
}

var stopwordsFREN = map[string]struct{}{
	// French
	"alors": {}, "ainsi": {}, "apres": {}, "assez": {}, "aucun": {}, "aussi": {}, "autre": {}, "autres": {},
	"avant": {}, "avec": {}, "avoir": {}, "cette": {}, "comme": {}, "comment": {}, "dans": {}, "depuis": {},
	"deux": {}, "donc": {}, "dont": {}, "elle": {}, "elles": {}, "encore": {}, "entre": {}, "etaient": {},
	"etait": {}, "etant": {}, "etes": {}, "etre": {}, "faire": {}, "fait": {}, "faut": {}, "hors": {},
	"leur": {}, "leurs": {}, "mais": {}, "meme": {}, "memes": {}, "moins": {}, "notre": {}, "nous": {},
	"parce": {}, "plus": {}, "pour": {}, "peut": {}, "quand": {}, "quel": {}, "quelle": {}, "quelles": {},
	"quels": {}, "sans": {}, "sera": {}, "sont": {}, "sous": {}, "suis": {}, "tout": {}, "tous": {},
	"toute": {}, "toutes": {}, "tres": {}, "voici": {}, "voila": {}, "votre": {}, "vous": {},
	"celui": {}, "celle": {}, "ceux": {}, "celles": {}, "ceci": {}, "cela": {},
	// Short French particles & phatic conversational acknowledgments (prevents recall noise on "ça va", "oui fais ça proprement stp", "ok merci")
	"les": {}, "des": {}, "une": {}, "aux": {}, "sur": {}, "par": {}, "pas": {}, "que": {}, "qui": {},
	"quoi": {}, "est": {}, "ont": {}, "son": {}, "ses": {}, "mon": {}, "mes": {}, "ton": {}, "tes": {},
	"nos": {}, "vos": {}, "cet": {}, "ces": {}, "oui": {}, "non": {},
	"ca": {}, "va": {}, "vas": {}, "vais": {}, "stp": {}, "svp": {}, "merci": {}, "ok": {}, "okay": {},
	"bon": {}, "bien": {}, "propre": {}, "proprement": {}, "parfait": {}, "super": {}, "daccord": {},
	"accord": {}, "salut": {}, "bonjour": {}, "bonsoir": {}, "coucou": {}, "ah": {}, "oh": {}, "euh": {},
	"bah": {}, "ben": {}, "svp.": {}, "plait": {}, "voir": {}, "fais": {},
	// English
	"about": {}, "after": {}, "again": {}, "also": {}, "been": {}, "before": {}, "being": {}, "between": {},
	"both": {}, "could": {}, "does": {}, "doing": {}, "done": {}, "each": {}, "from": {}, "have": {},
	"having": {}, "here": {}, "into": {}, "just": {}, "like": {}, "make": {}, "more": {}, "most": {},
	"much": {}, "must": {}, "only": {}, "other": {}, "over": {}, "same": {}, "should": {}, "some": {},
	"such": {}, "than": {}, "that": {}, "their": {}, "them": {}, "then": {}, "there": {}, "these": {},
	"they": {}, "this": {}, "those": {}, "through": {}, "under": {}, "very": {}, "what": {}, "when": {},
	"where": {}, "which": {}, "while": {}, "with": {}, "would": {}, "your": {},
	"the": {}, "and": {}, "for": {}, "are": {}, "was": {}, "were": {}, "has": {}, "had": {}, "not": {},
	"but": {}, "you": {}, "all": {}, "any": {}, "can": {}, "her": {}, "his": {}, "its": {}, "our": {},
	"out": {}, "who": {}, "how": {}, "why": {}, "did": {}, "got": {}, "get": {}, "thanks": {}, "thank": {},
	"please": {}, "hello": {}, "hey": {}, "sure": {}, "yeah": {}, "yep": {}, "nope": {},
}

func isStopword(w string) bool {
	if len(w) <= 1 {
		return true
	}
	_, ok := stopwordsFREN[w]
	return ok
}

var (
	conceptOnce    sync.Once
	conceptLexicon map[string][]string
)

var rawConceptClusters = map[string][]string{
	"@c_storage": {
		"disk", "disks", "disque", "disques", "storage", "stockage", "stocker", "ssd", "nvme", "hdd",
		"partition", "filesystem", "volume", "volumes", "espace", "space", "inode", "mount", "mounted",
		"gb", "gib", "tb", "tib", "mb", "mib", "go", "mo", "to", "octet", "octets", "bytes",
	},
	"@c_ram": {
		"ram", "memory", "memoire", "heap", "oom", "swap", "rss", "vram", "malloc", "allocation",
	},
	"@c_cpu": {
		"cpu", "cpus", "processeur", "processor", "core", "cores", "coeur", "coeurs", "thread", "threads",
		"gpu", "cuda", "compute", "calcul", "arm64", "amd64", "x86", "x64", "arch",
	},
	"@c_hardware": {
		"hardware", "materiel", "materielle", "materiels", "materielles", "machine", "machines",
		"ordinateur", "laptop", "pc", "workstation", "device", "appareil", "equipement", "baremetal",
		"compiler", "compilation",
	},
	"@c_capacity_limit": {
		"limit", "limits", "limite", "limites", "plafond", "ceiling", "quota", "quotas", "contrainte",
		"contraintes", "constraint", "constraints", "plein", "full", "saturer", "saturation", "saturated",
		"free", "libre", "libres", "restant", "remaining", "disponible", "available", "manque", "shortage",
		"maximum", "seuil", "threshold", "capacity", "capacite", "suffisant", "enough", "assez", "depasser",
		"overflow", "exhausted", "epuise",
	},
	"@c_network_port": {
		"port", "ports", "listen", "listening", "ecoute", "socket", "localhost", "loopback", "bind",
		"tcp", "udp", "endpoint", "endpoints", "ip", "proxy", "reverseproxy", "tunnel", "cors", "origin",
		"reseau", "network", "networking", "acces", "local",
	},
	"@c_url_domain": {
		"url", "urls", "uri", "domain", "domains", "domaine", "domaines", "dns", "cname", "subdomain",
		"website", "site", "http", "https", "ssl", "tls", "certificate", "certificat", "cloudflare",
	},
	"@c_email_contact": {
		"email", "emails", "mail", "mails", "courriel", "courriels", "inbox", "smtp", "imap", "dkim",
		"spf", "dmarc", "gmail", "recipient", "destinataire", "contact", "contacts", "adresse", "alerte",
		"alertes", "alerts", "envoyer", "send",
	},
	"@c_messaging_chat": {
		"whatsapp", "telegram", "slack", "discord", "sms", "webhook", "webhooks", "notification",
		"notifications", "channel", "canal",
	},
	"@c_auth": {
		"auth", "authentication", "authentification", "authentifier", "authenticate", "login", "connexion",
		"connecter", "signin", "signout", "logout", "oauth", "oauth2", "oidc", "sso", "jwt", "jwks",
		"bearer", "cookie", "cookies", "pkce", "issuer", "session",
	},
	"@c_credential_secret": {
		"secret", "secrets", "password", "passwords", "motdepasse", "passwd", "credential", "credentials",
		"identifiant", "identifiants", "apikey", "cle", "clef", "key", "keys", "token", "tokens", "jeton",
		"privatekey", "sha256", "hmac", "encryption", "chiffrement", "codeword", "code", "pin",
	},
	"@c_permission_role": {
		"role", "roles", "permission", "permissions", "access", "droit", "droits", "admin", "administrator",
		"administrateur", "responsable", "owner", "proprietaire", "policy", "rbac", "guard", "firewall",
		"ssrf", "sandbox", "privilege",
	},
	"@c_money_billing": {
		"price", "prices", "prix", "tarif", "tarifs", "pricing", "cost", "costs", "cout", "couts",
		"facture", "factures", "invoice", "invoices", "billing", "facturation", "payment", "payments",
		"paiement", "paiements", "reglement", "payer", "pay", "paid", "paye", "refund", "refunded",
		"remboursement", "rembourser", "discount", "remise", "reduction", "commission", "fee", "fees",
		"frais", "wallet", "portefeuille", "solde", "balance", "credit", "credits", "recharge", "recharger", "topup",
		"abonnement", "subscription", "budget", "montant", "amount", "devise", "currency",
		"xaf", "xof", "fcfa", "eur", "euro", "euros", "usd", "dollar", "dollars",
	},
	"@c_ai_inference": {
		"gateway", "passerelle", "inference", "llm", "openai", "anthropic", "completion", "completions",
		"embeddings", "failover", "routage", "routing",
	},
	"@c_payment_method": {
		"orangemoney", "orange", "mtn", "momo", "mobilemoney", "mobile", "stripe", "card", "carte",
		"bancaire", "visa", "mastercard", "virement", "transfer", "checkout", "wave", "paypal",
	},
	"@c_order_booking": {
		"order", "orders", "commande", "commandes", "panier", "cart", "livraison", "livrer", "delivery",
		"shipping", "expedition", "colis", "booking", "bookings", "reservation", "rendezvous",
		"appointment", "customer", "client", "acheteur", "insurer", "assureur", "assurance", "claim",
	},
	"@c_database": {
		"database", "databases", "bdd", "db", "sql", "sqlite", "postgres", "postgresql", "psql", "mysql",
		"mariadb", "mongodb", "mongo", "redis", "valkey", "pgvector", "chroma", "supabase", "d1",
		"table", "tables", "schema", "migration", "migrations", "query", "requete", "gorm", "orm", "crdt", "yjs",
	},
	"@c_deploy_ops": {
		"deploy", "deployment", "deploiement", "deployer", "docker", "dockerfile", "container", "containers",
		"conteneur", "conteneurs", "compose", "kubernetes", "k8s", "build", "builder", "release", "releases",
		"production", "prod", "staging", "daemon", "systemd", "service", "worker", "workers", "restart",
		"redemarrer", "launch", "lancement",
	},
	"@c_os_platform": {
		"linux", "ubuntu", "debian", "windows", "macos", "darwin", "osx", "ios", "iphone", "ipad",
		"android", "desktop", "tauri", "electron", "terminal", "cli", "tui", "deb", "dmg", "exe", "msi",
		"appimage", "install", "installer", "installation",
	},
	"@c_bug_error": {
		"bug", "bugs", "erreur", "erreurs", "error", "errors", "fail", "failed", "failure", "echec",
		"echoue", "crash", "panic", "exception", "timeout", "bloque", "blocked", "stuck", "fige", "broken",
		"casse", "deadlock", "leak", "fuite", "fix", "corriger", "correctif", "pitfall", "piege",
	},
	"@c_perf_speed": {
		"performance", "fast", "rapide", "vitesse", "speed", "slow", "lent", "latence", "latency",
		"traine", "lag", "fluide", "smooth", "throughput", "optimiser", "optimize", "cache", "kv",
	},
	"@c_ui_design": {
		"ui", "ux", "interface", "design", "theme", "dark", "sombre", "light", "clair", "color", "couleur",
		"logo", "icon", "icone", "animation", "card", "button", "bouton", "tab", "onglet", "modal",
		"scroll", "focus", "loading", "loader", "spinner", "preview", "apercu", "dashboard", "css", "tailwind",
	},
	"@c_media_video": {
		"video", "videos", "film", "audio", "son", "sound", "music", "musique", "voice", "voix", "image",
		"images", "photo", "png", "svg", "mp4", "render", "rendering", "rendu", "resolution", "fps", "lut",
	},
	"@c_time_schedule": {
		"date", "dates", "heure", "time", "jour", "day", "semaine", "week", "mois", "month", "annee", "year",
		"deadline", "echeance", "delai", "delay", "cron", "schedule", "planifier", "horaire", "calendrier",
		"duration", "duree", "timer", "quand",
	},
	"@c_goal_decision": {
		"objectif", "goal", "mission", "cible", "target", "decision", "decisions", "choix", "choice",
		"architecture", "strategy", "strategie", "roadmap", "regle", "regles", "rule", "rules",
		"preference", "preferences", "interdit", "forbidden", "obligatoire", "mandatory", "exigence",
		"requirement", "requirements", "rejected", "rejete", "retenu", "agreed", "convenu",
	},
	"@c_allergy_health": {
		"allergy", "allergic", "allergie", "allergique", "intolerance", "eat", "manger", "food",
		"nourriture", "diet", "regime", "health", "sante", "medical", "medicine", "medicament", "vet",
		"doctor", "medecin", "hospital", "hopital", "clinic", "cholesterol", "blood", "symptom",
	},
	"@c_medical_care": {
		"dr", "doctor", "doctors", "medecin", "medecins", "physician", "specialist", "ent",
		"dermatologist", "cardiologist", "dentist", "optometrist", "pediatrician", "psychiatrist", "surgeon",
		"prescription", "prescribed", "antibiotic", "antibiotics", "diagnosed", "diagnosis", "appointment",
		"checkup", "clinic", "hospital", "sinusitis", "infection", "uti", "patient",
	},
	"@c_health_device": {
		"device", "devices", "appareil", "smartwatch", "fitbit", "garmin", "hearing", "phonak",
		"cpap", "inhaler", "inhalation", "nebulizer", "glucometer", "accu", "monitor", "thermometer",
	},
	"@c_pet_animal": {
		"dog", "dogs", "chien", "chiens", "puppy", "breed", "race", "collar", "leash", "retriever",
		"golden", "poodle", "shepherd", "labrador", "bulldog", "terrier", "beagle", "husky",
		"cat", "cats", "chat", "kitten", "pet", "pets", "animal", "animals", "turtle", "turtles", "tortue",
	},
	"@c_vehicle_transport": {
		"vehicle", "vehicles", "vehicule", "car", "cars", "voiture", "truck", "pickup", "suv", "sedan",
		"ford", "mustang", "f150", "toyota", "honda", "tesla", "bmw", "bike", "bicycle", "velo",
		"motorcycle", "moto", "drive", "driving", "roadtrip", "airline", "airlines", "flight", "flights",
		"fly", "flying", "airport", "plane", "united", "delta",
	},
	"@c_jewelry_gift": {
		"jewelry", "jewellery", "bijou", "bijoux", "necklace", "collier", "ring", "bague", "bracelet",
		"earring", "earrings", "locket", "pendant", "brooch", "watch", "montre", "gift", "cadeau",
	},
	"@c_food_kitchen": {
		"kitchen", "cuisine", "gadget", "appliance", "instantpot", "airfryer", "fryer", "smoker", "grill",
		"oven", "stove", "blender", "mixer", "recipe", "recipes", "recette", "ingredient", "ingredients",
		"omelette", "egg", "eggs", "oeuf", "oeufs", "meal", "grocery", "groceries", "supermarket",
		"cooking", "cook", "bake", "baked", "baking", "cake", "dish", "icecream",
	},
	"@c_citrus_drink": {
		"citrus", "lemon", "lemons", "lime", "limes", "orange", "oranges", "grapefruit", "tangerine", "yuzu",
		"cocktail", "cocktails", "bitters", "gimlet", "margarita", "mojito", "sangria", "whiskey", "vodka",
	},
	"@c_food_delivery": {
		"delivery", "deliver", "livraison", "takeout", "doordash", "ubereats", "uber", "eats",
		"grubhub", "instacart", "postmates", "dominos", "pizza",
	},
	"@c_baking_bread": {
		"bake", "baked", "baking", "bread", "sourdough", "baguette", "pastry", "croissant",
		"muffin", "muffins", "cookie", "cookies", "cake", "pie", "tart", "dough", "crust", "flour",
	},
	"@c_cuisine_type": {
		"cuisine", "cuisines", "indian", "ethiopian", "italian", "mexican", "thai", "japanese",
		"chinese", "spanish", "korean", "mediterranean", "french", "vietnamese", "greek", "vegan", "plantbased",
	},
	"@c_furniture_decor": {
		"furniture", "meuble", "meubles", "couch", "sofa", "chair", "armchair", "desk", "table",
		"bookshelf", "bookcase", "dresser", "cabinet", "stool", "ottoman", "pillow", "pillows",
		"mattress", "shelf", "shelves", "assemble", "assembled", "rearranged", "ikea",
	},
	"@c_real_estate": {
		"property", "properties", "townhouse", "condo", "condos", "bungalow", "duplex", "house",
		"apartment", "bedroom", "mortgage", "realtor", "offer", "househunting", "renovating", "renovation",
	},
	"@c_home_relocation": {
		"move", "moved", "moving", "relocate", "relocation", "demenager", "demenagement", "apartment",
		"appartement", "suburb", "suburbs", "banlieue", "downtown", "neighborhood", "quartier",
		"country", "hometown", "city", "house", "maison", "live", "living", "habiter",
	},
	"@c_family_event": {
		"relative", "relatives", "family", "fam", "famille", "parents", "mother", "father", "mom", "dad",
		"aunt", "uncle", "cousin", "brother", "sister", "grandma", "grandmother", "grandfather",
		"wedding", "weddings", "married", "mariage", "marriage", "parent", "kid", "kids", "child", "children",
		"youth", "son", "daughter", "baby", "babies", "newborn", "twins",
	},
	"@c_marital_status": {
		"relationship", "marital", "single", "unmarried", "married", "divorced", "engaged",
		"fiance", "fiancee", "spouse", "partner", "boyfriend", "girlfriend", "husband", "wife", "widowed",
		"breakup", "dating", "couple",
	},
	"@c_lgbtq_identity": {
		"identity", "transgender", "trans", "lgbt", "lgbtq", "queer", "pride", "parade", "gender",
	},
	"@c_edu_career": {
		"education", "educaton", "edu", "degree", "university", "college", "major", "study", "studying",
		"career", "profession", "counseling", "counselor", "psychology", "mental", "therapist",
		"thesis", "conference", "publication", "publications", "paper", "research", "workshop",
	},
	"@c_photo_camera": {
		"photography", "photographer", "camera", "cameras", "lens", "lenses", "flash", "tripod",
		"shutter", "aperture", "dslr", "mirrorless", "nikon", "canon", "sony", "fujifilm",
	},
	"@c_stress_wellness": {
		"destress", "stress", "stressed", "relax", "relaxing", "unwind", "winding", "headspace",
		"meditation", "mindfulness", "peace",
	},
	"@c_charity_volunteer": {
		"charity", "charities", "volunteer", "volunteered", "volunteering", "fundraiser", "fundraising",
		"nonprofit", "donate", "donation", "shelter",
	},
	"@c_museum_art": {
		"museum", "museums", "exhibition", "exhibit", "exhibits", "gallery", "dinosaur", "dinosaurs",
		"fossil", "sculpture", "artifact", "artifacts", "conservation", "pottery", "painting", "ceramic",
	},
	"@c_apparel_clothes": {
		"clothing", "clothes", "shirt", "dress", "pants", "jeans", "jacket", "coat", "blazer", "suit",
		"boots", "shoes", "sneakers", "outfit", "wardrobe", "drycleaning", "tailor", "zara",
	},
	"@c_plant_garden": {
		"plant", "plants", "houseplant", "succulent", "fern", "orchid", "nursery", "repot",
		"fertilizer", "garden", "gardening",
	},
	"@c_classical_music": {
		"classical", "orchestra", "symphony", "violin", "cello", "piano", "clarinet", "guitar",
		"vivaldi", "bach", "mozart", "beethoven", "composer",
	},
	"@c_hobby_activity": {
		"activity", "activities", "activite", "activites", "partake", "hobby", "hobbies", "loisir", "loisirs",
		"pastime", "pottery", "clay", "painting", "paint", "camping", "camp", "hiking", "hike", "swimming", "swim",
		"running", "surfing", "gardening", "cooking", "baking", "violin", "guitar", "piano", "yoga", "basketball",
		"museum",
	},
	"@c_outdoor_nature": {
		"nature", "outdoor", "outdoors", "camping", "camp", "campfire", "tent", "hiking", "hike", "trail",
		"mountain", "mountains", "woods", "forest", "beach", "lake", "park", "national", "marshmallow", "marshmallows",
	},
	"@c_religion_faith": {
		"church", "religious", "religion", "temple", "mosque", "chapel", "parish", "episcopal",
		"prayer", "faith", "spiritual", "bible", "conservative", "conservatives",
	},
	"@c_character_trait": {
		"personality", "trait", "traits", "character", "thoughtful", "caring", "empathetic", "empathy",
		"kind", "kindness", "drive", "driven", "passionate", "resilient", "resilience", "authentic",
		"generous", "supportive", "optimistic",
	},
	"@c_social_support": {
		"support", "supports", "supported", "supporting", "mentor", "mentors", "mentorship",
		"rocks", "encourage", "encouraged", "motivate", "motivated", "ally", "allies", "accept",
	},
	"@c_project_research": {
		"project", "projects", "led", "leading", "solo", "competition", "symposium", "poster",
		"capstone", "research", "case", "experiment",
	},
	"@c_fitness_workout": {
		"fitness", "workout", "workouts", "exercise", "gym", "jog", "jogging", "running", "yoga",
		"pilates", "zumba", "bodypump", "weightlifting", "strength", "cardio", "abs",
	},
	"@c_aquarium_fish": {
		"aquarium", "aquariums", "tank", "tanks", "fish", "freshwater", "tetras", "tetra",
		"gourami", "gouramis", "catfish", "betta", "guppy", "nitrite", "gallon",
	},
	"@c_culture_leisure": {
		"music", "concert", "band", "song", "album", "festival", "festivals", "show", "movie", "film", "films",
		"cinema", "cinematography", "streaming", "netflix", "hulu", "disney", "spotify", "podcast",
		"book", "books", "novel", "read", "reading", "author",
		"sport", "sports", "basketball", "surfing", "hiking", "camping", "running", "workout", "gym",
		"swimming", "pool", "rooftop", "hotel", "trip", "vacation",
	},
	// Unambiguous bilingual FR/EN weekday & month temporal grounding (abbreviated header forms
	// like "Mon]" / "(Sat)" and capitalized "May" are matched structurally to avoid French "mon" or English modal "may").
	"@c_dow_mon": {"monday", "lundi"},
	"@c_dow_tue": {"tuesday", "tues", "mardi"},
	"@c_dow_wed": {"wednesday", "mercredi"},
	"@c_dow_thu": {"thursday", "thur", "thurs", "jeudi"},
	"@c_dow_fri": {"friday", "vendredi"},
	"@c_dow_sat": {"saturday", "samedi"},
	"@c_dow_sun": {"sunday", "dimanche"},
	"@c_mon_01":  {"january", "jan", "janvier"},
	"@c_mon_02":  {"february", "feb", "fevrier"},
	"@c_mon_03":  {"march", "mar", "mars"},
	"@c_mon_04":  {"april", "apr", "avril"},
	"@c_mon_05":  {"mai"},
	"@c_mon_06":  {"june", "jun", "juin"},
	"@c_mon_07":  {"july", "jul", "juillet"},
	"@c_mon_08":  {"august", "aug", "aout"},
	"@c_mon_09":  {"september", "sep", "sept", "septembre"},
	"@c_mon_10":  {"october", "oct", "octobre"},
	"@c_mon_11":  {"november", "nov", "novembre"},
	"@c_mon_12":  {"december", "dec", "decembre"},
}

func initConceptLexicon() {
	conceptLexicon = make(map[string][]string, 1024)
	add := func(term, concept string) {
		if term == "" {
			return
		}
		existing := conceptLexicon[term]
		for _, c := range existing {
			if c == concept {
				return
			}
		}
		conceptLexicon[term] = append(existing, concept)
	}
	for concept, words := range rawConceptClusters {
		for _, w := range words {
			var folded strings.Builder
			for _, r := range w {
				if isTokenRune(r) {
					folded.WriteRune(foldRune(r))
				}
			}
			fw := folded.String()
			add(fw, concept)
			add(stemFREN(fw), concept)
		}
	}
}

func detectStructuralConcepts(raw string, rawTokens []string, addConcept func(string)) {
	low := strings.ToLower(raw)
	if strings.Contains(low, "@") && (strings.Contains(low, ".ai") || strings.Contains(low, ".com") || strings.Contains(low, ".dev") || strings.Contains(low, ".fr") || strings.Contains(low, ".org") || strings.Contains(low, ".io") || strings.Contains(low, ".net")) {
		addConcept("@c_email_contact")
	}
	if strings.Contains(low, "/dev/nvme") || strings.Contains(low, "/dev/sd") || strings.Contains(low, "/dev/vd") {
		addConcept("@c_storage")
		addConcept("@c_hardware")
	}
	if strings.Contains(low, "127.0.0.1") || strings.Contains(low, "localhost:") || strings.Contains(low, "0.0.0.0:") {
		addConcept("@c_network_port")
	}
	if strings.Contains(low, "sk_") || strings.Contains(low, "dk_") || strings.Contains(low, "eut_") || strings.Contains(low, "ghp_") || strings.Contains(low, "bearer ") {
		addConcept("@c_auth")
		addConcept("@c_credential_secret")
	}
	if strings.Contains(low, "%") {
		for _, needle := range []string{"90%", "95%", "96%", "97%", "98%", "99%", "100%"} {
			if strings.Contains(low, needle) {
				addConcept("@c_capacity_limit")
				break
			}
		}
	}
	// Detect currency symbols attached to amounts ("$25", "$120", "€40", "£30").
	for idx := 0; idx+1 < len(raw); idx++ {
		if raw[idx] == '$' && raw[idx+1] >= '0' && raw[idx+1] <= '9' {
			addConcept("@c_money_billing")
			break
		}
	}
	if strings.Contains(raw, "€") || strings.Contains(raw, "£") {
		addConcept("@c_money_billing")
	}
	// Detect abbreviated weekday stamps in headers ("[2026-12-29 01:17 Tue]" or "(Sat)") and capitalized "May".
	for _, pair := range [][2]string{
		{" mon]", "@c_dow_mon"}, {"(mon)", "@c_dow_mon"},
		{" tue]", "@c_dow_tue"}, {"(tue)", "@c_dow_tue"},
		{" wed]", "@c_dow_wed"}, {"(wed)", "@c_dow_wed"},
		{" thu]", "@c_dow_thu"}, {"(thu)", "@c_dow_thu"},
		{" fri]", "@c_dow_fri"}, {"(fri)", "@c_dow_fri"},
		{" sat]", "@c_dow_sat"}, {"(sat)", "@c_dow_sat"},
		{" sun]", "@c_dow_sun"}, {"(sun)", "@c_dow_sun"},
	} {
		if strings.Contains(low, pair[0]) {
			addConcept(pair[1])
		}
	}
	if strings.Contains(raw, "May ") || strings.Contains(raw, " May") {
		addConcept("@c_mon_05")
	}
	// Persona / self-disclosure <-> personalized open-ended recommendation grounding:
	// links explicit user trait/preference statements ("as an aspiring...", "I prefer...", "fan of...")
	// with open-ended recommendation queries ("recommend... for me", "might find interesting", "likely enjoy").
	for _, marker := range []string{
		"as a ", "as an ", "i prefer ", "i also like ", "i really like ", "i love ", "i enjoy ",
		"fan of ", "my favorite ", "keen on ", "interested in ", "aspiring ",
		"je prefere ", "je préfère ", "j'aime ", "j'adore ", "en tant que ", "mon prefere ",
		"recommend ", "suggest ", "might find interesting", "would i like", "likely enjoy",
		"likely to pursue", "likely have", "me conseille", "me recommande",
	} {
		if strings.Contains(low, marker) {
			addConcept("@c_persona_pref")
			break
		}
	}
	// Detect ISO / slash calendar dates (e.g. "[2026-12-29" or "[2023/04/15") so month queries
	// in French or English ("en avril", "in March and April") match timestamped session events.
	for idx := 0; idx+7 <= len(low); idx++ {
		if (low[idx] == '1' || low[idx] == '2') &&
			low[idx+1] >= '0' && low[idx+1] <= '9' &&
			low[idx+2] >= '0' && low[idx+2] <= '9' &&
			low[idx+3] >= '0' && low[idx+3] <= '9' &&
			(low[idx+4] == '-' || low[idx+4] == '/') &&
			low[idx+5] >= '0' && low[idx+5] <= '1' &&
			low[idx+6] >= '0' && low[idx+6] <= '9' {
			mm := low[idx+5 : idx+7]
			if mm >= "01" && mm <= "12" {
				addConcept("@c_mon_" + mm)
			}
			idx += 6
		}
	}
	// Detect inline US slash dates like "on 2/15", "on 2/8", "on 11/24" (month 1..12 / day 1..31).
	for _, pref := range []string{" on ", " from ", " since "} {
		search := low
		for {
			pos := strings.Index(search, pref)
			if pos < 0 {
				break
			}
			rest := search[pos+len(pref):]
			search = rest
			sl := strings.IndexByte(rest, '/')
			if sl < 1 || sl > 2 {
				continue
			}
			mStr := rest[:sl]
			dEnd := sl + 1
			for dEnd < len(rest) && rest[dEnd] >= '0' && rest[dEnd] <= '9' {
				dEnd++
			}
			if dEnd == sl+1 || dEnd > sl+3 {
				continue
			}
			if dEnd < len(rest) && rest[dEnd] == '/' {
				continue
			}
			mVal, dVal := 0, 0
			for k := 0; k < len(mStr); k++ {
				if mStr[k] < '0' || mStr[k] > '9' {
					mVal = -1
					break
				}
				mVal = mVal*10 + int(mStr[k]-'0')
			}
			for k := sl + 1; k < dEnd; k++ {
				dVal = dVal*10 + int(rest[k]-'0')
			}
			if mVal >= 1 && mVal <= 12 && dVal >= 1 && dVal <= 31 {
				if mVal < 10 {
					addConcept("@c_mon_0" + string(rune('0'+mVal)))
				} else {
					addConcept("@c_mon_1" + string(rune('0'+(mVal-10))))
				}
			}
		}
	}
	for i, tok := range rawTokens {
		// Detect size tokens like 10g, 468g, 14gi, 500mb, 256mib, 2tb.
		if len(tok) >= 2 && tok[0] >= '0' && tok[0] <= '9' {
			j := 0
			for j < len(tok) && tok[j] >= '0' && tok[j] <= '9' {
				j++
			}
			if j > 0 && j < len(tok) {
				unit := tok[j:]
				switch unit {
				case "g", "gb", "gib", "go", "t", "tb", "tib", "to", "mb", "mib", "mo":
					addConcept("@c_storage")
					addConcept("@c_hardware")
					addConcept("@c_capacity_limit")
				case "ms", "ns", "us":
					addConcept("@c_perf_speed")
				}
			} else if j == len(tok) && i+1 < len(rawTokens) {
				switch rawTokens[i+1] {
				case "g", "gb", "gib", "go", "tb", "tib", "to", "mb", "mib", "mo":
					addConcept("@c_storage")
					addConcept("@c_hardware")
					addConcept("@c_capacity_limit")
				case "xaf", "xof", "fcfa", "eur", "euros", "euro", "usd", "dollars", "dollar":
					addConcept("@c_money_billing")
				}
			}
		}
	}
}

func analyzeText(s string, includeConcepts bool) []string {
	rawTokens := scanTokens(s)
	if len(rawTokens) == 0 {
		return nil
	}
	if includeConcepts {
		conceptOnce.Do(initConceptLexicon)
	}
	out := make([]string, 0, len(rawTokens)*2)
	var conceptsSeen map[string]struct{}
	addConcept := func(c string) {
		if conceptsSeen == nil {
			conceptsSeen = make(map[string]struct{}, 8)
		}
		if _, dup := conceptsSeen[c]; !dup {
			conceptsSeen[c] = struct{}{}
			out = append(out, c)
		}
	}

	contentCount := 0
	for _, w := range rawTokens {
		if isStopword(w) {
			if includeConcepts {
				// Words like "assez" carry capacity/sufficiency intent even if common.
				for _, c := range conceptLexicon[w] {
					addConcept(c)
				}
			}
			continue
		}
		contentCount++
		out = append(out, w)
		stem := stemFREN(w)
		var silentE string
		if stem != w {
			out = append(out, stem)
			// Restore English silent -e base for -ed / -ing inflections (moved/moving -> move,
			// shared/sharing -> share, participated -> participate, created -> create) without
			// stripping -e from bare French words like "porte" or "carte".
			if (strings.HasSuffix(w, "ed") || strings.HasSuffix(w, "ing")) && needsSilentERestoration(stem) {
				silentE = stem + "e"
				if silentE != w {
					out = append(out, silentE)
				} else {
					silentE = ""
				}
			}
		}
		if includeConcepts {
			for _, c := range conceptLexicon[w] {
				addConcept(c)
			}
			if stem != w {
				for _, c := range conceptLexicon[stem] {
					addConcept(c)
				}
			}
			if silentE != "" {
				for _, c := range conceptLexicon[silentE] {
					addConcept(c)
				}
			}
		}
	}
	if includeConcepts {
		detectStructuralConcepts(s, rawTokens, addConcept)
	}
	// Pure phatic / stopword messages ("ça va", "oui fais ça proprement stp", "ok merci")
	// deliberately emit nil so automatic recall injects 0 bytes of noise into context.
	return out
}
