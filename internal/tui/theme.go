package tui

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"regexp"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"go.yaml.in/yaml/v3"
)

//go:embed theme.yaml
var defaultTheme []byte

type themeConfig struct {
	Borders    bool                      `yaml:"borders"`
	Watched    string                    `yaml:"watched"`
	InProgress string                    `yaml:"in_progress"`
	Colors     map[string]lipgloss.Color `yaml:"colors"`
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func parseTheme(data []byte) (themeConfig, error) {
	var cfg themeConfig
	if err := yaml.Unmarshal(defaultTheme, &cfg); err != nil {
		return cfg, err
	}
	colors := cfg.Colors
	cfg.Colors = nil
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && err != io.EOF {
		return cfg, err
	}
	for name, value := range cfg.Colors {
		if _, ok := colors[name]; !ok {
			return cfg, fmt.Errorf("unknown color %q", name)
		}
		if !hexColor.MatchString(string(value)) {
			return cfg, fmt.Errorf("colors.%s must be a quoted hex color like %q", name, "#AABBCC")
		}
		colors[name] = value
	}
	cfg.Colors = colors
	for name, marker := range map[string]string{"watched": cfg.Watched, "in_progress": cfg.InProgress} {
		r, n := utf8.DecodeRuneInString(marker)
		if n != len(marker) || !unicode.IsPrint(r) || lipgloss.Width(marker) != 1 {
			return cfg, fmt.Errorf("%s must be a single printable character one terminal cell wide", name)
		}
	}
	return cfg, nil
}

func init() {
	if err := SetTheme(nil); err != nil {
		panic(err)
	}
}

// SetTheme applies optional overrides before the browser and its inputs are created.
func SetTheme(data []byte) error {
	cfg, err := parseTheme(data)
	if err != nil {
		return err
	}
	theme = newStyles(cfg)
	return nil
}
