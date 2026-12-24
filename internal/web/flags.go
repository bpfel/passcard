package web

import (
	"html/template"
)

// flagArt holds small, simplified flags on a 20×14 canvas, by language code.
// Drawn inline because emoji flags do not show on every system.
var flagArt = map[string]string{
	"de": `<path fill="#000" d="M0 0h20v14H0z"/><path fill="#d00" d="M0 4.67h20V14H0z"/><path fill="#ffce00" d="M0 9.33h20V14H0z"/>`,
	"en": `<path fill="#012169" d="M0 0h20v14H0z"/><path stroke="#fff" stroke-width="2.8" d="M0 0l20 14M20 0L0 14"/><path stroke="#c8102e" stroke-width="1" d="M0 0l20 14M20 0L0 14"/><path stroke="#fff" stroke-width="4.6" d="M10 0v14M0 7h20"/><path stroke="#c8102e" stroke-width="2.8" d="M10 0v14M0 7h20"/>`,
	"fr": `<path fill="#fff" d="M0 0h20v14H0z"/><path fill="#002654" d="M0 0h6.67v14H0z"/><path fill="#ce1126" d="M13.33 0H20v14h-6.67z"/>`,
	"it": `<path fill="#fff" d="M0 0h20v14H0z"/><path fill="#009246" d="M0 0h6.67v14H0z"/><path fill="#ce2b37" d="M13.33 0H20v14h-6.67z"/>`,
}

// flag renders the flag for a language, labelled with the language's name.
func flag(code, name string) template.HTML {
	n := template.HTMLEscapeString(name)
	return template.HTML(`<svg class="flag" viewBox="0 0 20 14" width="20" height="14" role="img" aria-label="` + n + `"><title>` + n + `</title>` + flagArt[code] + `</svg>`)
}
