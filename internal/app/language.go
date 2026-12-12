package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"fontlens/internal/fonts"
	"fontlens/internal/localize"
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
)

const (
	english = "en"
	chinese = "zh-Hans"
)

func defaultLanguage(preferred []string) string {
	if len(preferred) > 0 {
		base, _, _ := strings.Cut(preferred[0], "-")
		if strings.EqualFold(base, "zh") {
			return chinese
		}
	}
	return english
}

func (a *appState) t(zh, en string) string {
	if a.language == chinese {
		return zh
	}
	return en
}

func (a *appState) errorText(err error) string {
	return localize.ErrorText(err, a.language == chinese)
}

func (a *appState) fontName(face fonts.Entry) string {
	if face.NameMissing {
		return fmt.Sprintf(a.t("名称未提供 · %s · 面 %d", "Name unavailable · %s · Face %d"), filepath.Base(face.Path), face.Index+1)
	}
	return face.FullName
}

func (a *appState) toggleLanguage() {
	a.metadataRows = nil
	a.language = a.t(english, chinese)
	a.languageOverride = a.language
	mygo.App.SetLanguages(a.language)
	a.selectPreviewPreset(a.previewPreset)
	a.saveSettings()
}
