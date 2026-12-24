package web

// ui holds the engine's own interface strings. Content strings come from the
// content directory; these are only the words around them.
var ui = map[string]map[string]string{
	"en": {
		"card":              "Card",
		"cv":                "CV",
		"highlights":        "Stations",
		"languages":         "Languages",
		"links":             "Elsewhere",
		"full_cv":           "Full CV",
		"language":          "Language",
		"notfound":          "Not found",
		"notfound_text":     "There is nothing at this address.",
		"back":              "Back to the card",
		"avatar_alt":        "Pixel-art portrait of",
		"full_for":          "Full view for",
		"forget":            "Not you? Forget this device",
		"download_cv":       "Download CV (PDF)",
		"pass_invalid":      "This Pass is no longer valid",
		"pass_invalid_text": "The link has expired or was revoked. The public card is still here.",
	},
	"de": {
		"card":              "Karte",
		"cv":                "Lebenslauf",
		"highlights":        "Stationen",
		"languages":         "Sprachen",
		"links":             "Anderswo",
		"full_cv":           "Ganzer Lebenslauf",
		"language":          "Sprache",
		"notfound":          "Nicht gefunden",
		"notfound_text":     "Unter dieser Adresse gibt es nichts.",
		"back":              "Zurück zur Karte",
		"avatar_alt":        "Pixel-Porträt von",
		"full_for":          "Vollansicht für",
		"forget":            "Nicht Sie? Gerät vergessen",
		"download_cv":       "Lebenslauf herunterladen (PDF)",
		"pass_invalid":      "Dieser Pass ist nicht mehr gültig",
		"pass_invalid_text": "Der Link ist abgelaufen oder wurde widerrufen. Die öffentliche Karte ist weiterhin hier.",
	},
}
