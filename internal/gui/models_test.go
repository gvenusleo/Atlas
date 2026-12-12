package gui

import (
	"slices"
	"testing"

	"github.com/gvenusleo/atlas/internal/config"
)

func TestSaveModelPreservesThinkingDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, thinking string
		values         []string
	}{
		{"显式关闭", "off", []string{"low", "high", "off"}},
		{"首档默认", "", []string{"high", "low"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			var a App
			p := &a.settings.models
			model := config.Model{ReasoningOptions: []config.ReasoningOption{{
				Type: config.ReasoningTypeEffort, Values: tc.values,
			}}}
			p.cfg = &config.Settings{
				DefaultModel:    "p/a",
				DefaultThinking: tc.thinking,
				Providers: map[string]config.Provider{
					"p": {Models: map[string]config.Model{"a": model}},
				},
			}
			p.openProvider("p")
			a.editModel("a")
			p.modelForm.levels[slices.Index(thinkingLevels, "medium")] = true
			a.saveModel()
			if f := p.modelForm; f != nil {
				t.Fatalf("模型未保存：%s %s", f.err, f.levelsErr)
			}
			saved, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			got := saved.Providers["p"].Models["a"].ReasoningOptions
			want := append(slices.Clone(tc.values), "medium")
			if len(got) != 1 || got[0].Type != config.ReasoningTypeEffort ||
				!slices.Equal(got[0].Values, want) || saved.DefaultThinking != tc.thinking {
				t.Fatalf("保存后思考选项为 %v，默认值为 %q，期望档位 %v，默认值 %q",
					got, saved.DefaultThinking, want, tc.thinking)
			}
		})
	}
}
