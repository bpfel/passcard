package web

// ui holds the engine's own interface strings. Content strings come from the
// content directory; these are only the words around them.
var ui = map[string]map[string]string{
	"en": {
		"card":          "Card",
		"cv":            "CV",
		"highlights":    "Stations",
		"languages":     "Languages",
		"links":         "Elsewhere",
		"full_cv":       "Full CV",
		"language":      "Language",
		"notfound":      "Not found",
		"notfound_text": "There is nothing at this address.",
		"back":          "Back to the card",
		"avatar_alt":    "Pixel-art portrait of",
	},
	"de": {
		"card":          "Karte",
		"cv":            "Lebenslauf",
		"highlights":    "Stationen",
		"languages":     "Sprachen",
		"links":         "Anderswo",
		"full_cv":       "Ganzer Lebenslauf",
		"language":      "Sprache",
		"notfound":      "Nicht gefunden",
		"notfound_text": "Unter dieser Adresse gibt es nichts.",
		"back":          "Zurück zur Karte",
		"avatar_alt":    "Pixel-Porträt von",
	},
}
