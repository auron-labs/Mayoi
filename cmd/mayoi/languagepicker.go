package main

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"

	"mayoi/internal/highlight"
	"mayoi/internal/plugin"
	"mayoi/locales"
)

// languageChoice is a row of the box of languages: Auto Detect, or a
// language by its id, of a plugin or of Mayoi's own.
type languageChoice struct {
	auto      bool
	id, label string
	owner     *plugin.Plugin
}

// documentLanguages are the languages a document can be set to: Plain
// Text first, then Mayoi's and the plugins' by name, a plugin's taking
// the place of Mayoi's of the same id.
func documentLanguages() []languageChoice {
	choices := map[string]languageChoice{
		"jsonc": {id: "jsonc", label: "JSONC"},
	}
	for _, l := range highlight.Languages() {
		id := highlight.ID(l)
		if id == "plaintext" {
			continue
		}
		choices[id] = languageChoice{id: id, label: highlight.DisplayName(l)}
	}
	if plugins != nil {
		for _, p := range plugins.enabled() {
			for _, lang := range p.Contributes.Languages {
				id, label := strings.ToLower(lang.ID), lang.ID
				if builtin, ok := choices[id]; ok {
					label = builtin.label
				} else if lexer := p.Lexer(id); lexer != nil {
					label = highlight.DisplayName(lexer)
				}
				choices[id] = languageChoice{id: id, label: label, owner: p}
			}
		}
	}
	list := make([]languageChoice, 0, len(choices)+1)
	for _, choice := range choices {
		list = append(list, choice)
	}
	slices.SortFunc(list, func(a, b languageChoice) int {
		return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label))
	})
	return append([]languageChoice{{id: "plaintext", label: highlight.DisplayName(nil)}}, list...)
}

// openLanguagePicker shows the box of languages for the active editor's
// document, on the one it has now. Below Auto Detect it offers to give
// every file like it a language.
func (a *app) openLanguagePicker() {
	ed := a.activeEditor()
	if ed == nil {
		return
	}
	d := ed.document
	var globs []string
	if d.path != "" {
		globs = associationGlobs(d.path)
	}
	list := append([]languageChoice{{auto: true, label: locales.LanguageAutoDetect()}}, documentLanguages()...)
	items := []pickItem{{Label: list[0].label, Description: autoLanguageName(d)}}
	for _, g := range globs {
		items = append(items, pickItem{Label: locales.LanguageAssociate(g)})
	}
	extra := len(globs)
	current := 0
	for _, choice := range list[1:] {
		detail := choice.id
		if choice.owner != nil {
			detail += " · " + choice.owner.Title()
		}
		items = append(items, pickItem{Label: choice.label, Description: detail})
		// A plugin's language takes the row of Mayoi's of its id, so the
		// id alone finds the row.
		if d.language != "" && choice.id == d.language {
			current = len(items) - 1
		}
	}
	items[current].current = true
	a.openPluginPicker(items, locales.LanguagePick(), func(i int) {
		switch {
		case i < 0 || !containsDoc(a.docs, d):
		case i == 0:
			a.chooseLanguage(d, list[0])
		case i <= extra:
			a.openAssociationPicker(d, globs[i-1])
		default:
			a.chooseLanguage(d, list[i-extra])
		}
	})
	a.pluginPick.icon, a.pluginPick.first = iconFileCode, current
}

// associationGlobs are the globs the box offers to give every file like
// path a language: its extension's, and its name's, when the extension is
// none or one no language has, as Dockerfile.dev.
func associationGlobs(path string) []string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	if ext == "" || ext == base {
		return []string{base}
	}
	globs := []string{"*" + ext}
	if highlight.Lexer("file"+ext) == nil {
		globs = append(globs, base)
	}
	return globs
}

// openAssociationPicker asks the language that files matching glob have,
// on that of d. Only the highlighter's are offered, as the setting names
// those alone.
func (a *app) openAssociationPicker(d *document, glob string) {
	langs := highlight.Languages()
	current := languageOf(d)
	items := make([]pickItem, len(langs))
	first := 0
	for i, l := range langs {
		items[i] = pickItem{Label: highlight.DisplayName(l), Description: highlight.ID(l)}
		if highlight.ID(l) == current {
			items[i].current, first = true, i
		}
	}
	a.openPluginPicker(items, locales.LanguageAssociatePick(glob), func(i int) {
		if i >= 0 {
			a.associateLanguage(d, glob, highlight.ID(langs[i]))
		}
	})
	a.pluginPick.icon, a.pluginPick.first = iconFileCode, first
}

// associateLanguage gives the files that match glob the language in the
// person's settings, and each file open in a window its language from
// then: d too, rather than one chosen for it. The plugins' tick of each
// window moves the files whose language changed to their new servers.
func (a *app) associateLanguage(d *document, glob, language string) {
	m := maps.Clone(a.settings.FileAssociations)
	if m == nil {
		m = map[string]string{}
	}
	m[glob] = language
	a.settings.FileAssociations = m
	a.settings.Changed()
	highlight.SetAssociations(m)
	// rehighlight leaves a language chosen for a file, as it should for
	// every file but the one the glob is of.
	d.language, d.languageOwner, d.lexerOwner = "", "", nil
	projects := a.host.everyProject()
	if len(projects) == 0 {
		projects = []*app{a}
	}
	for _, p := range projects {
		p.rehighlight()
		p.invalidate()
	}
}

// chooseLanguage sets a document's language, or for Auto Detect has its
// file name decide it again. Its text, selection and undo stay as they
// are, and the plugins' tick moves it to the new language's server.
func (a *app) chooseLanguage(d *document, ch languageChoice) {
	if ch.auto {
		a.clearDocumentLanguage(d)
	} else {
		a.setDocumentLanguage(d, ch.owner, ch.id)
	}
	a.invalidate()
}

// autoLexer is the lexer a document's file name gives it, as Auto Detect
// finds it: a plugin's, or else Mayoi's.
func autoLexer(d *document) chroma.Lexer {
	if p, l := pluginLanguageOf(d.path); l != nil {
		if lexer := p.Lexer(l.ID); lexer != nil {
			return lexer
		}
	}
	if d.path == "" && d.markdown {
		return highlight.Lexer("untitled.md")
	}
	return highlight.Lexer(d.path)
}

// autoLanguageName is the name of the language Auto Detect gives a
// document.
func autoLanguageName(d *document) string {
	if p, l := pluginLanguageOf(d.path); l != nil && p.Lexer(l.ID) == nil {
		return l.ID
	}
	return highlight.DisplayName(autoLexer(d))
}

// documentLanguageName is the name of a document's language as the
// status bar shows it.
func documentLanguageName(d *document) string {
	if d.language == "jsonc" {
		return "JSONC"
	}
	if d.language != "" && d.language != "plaintext" && d.hl.Lexer() == nil {
		return d.language
	}
	return highlight.DisplayName(d.hl.Lexer())
}
