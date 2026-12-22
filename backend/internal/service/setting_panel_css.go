package service

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const panelCustomCSSKey = "panel_custom_css"
const builtInPanelCSSID = "builtin-design"

// previousBuiltInPanelCSSHashes are SHA-256 hashes of every earlier preset.
// A saved preset matching one of them is replaced by the current preset.
var previousBuiltInPanelCSSHashes = map[string]bool{
	"af19acdcd9d1ae3ec7e4f1ec8b1ca4c2027e9b0d01d441c58c5e42e24d98b371": true, // v1
	"057f4b2519993880fa285bdf1e4809c1bfdd83ce4709750533b142d0176e4888": true, // v2
	"e43a13b5c0a2579ea277b888763d8ecc18b4266fc93a91f6ee6fde6092b1b066": true, // v3
	"6906116b178a58acbd03d3280b8744f966ff3752910bcb350bbacfbce3e91891": true, // v4
	"cae607b1c00f3d74ca6f1d1d78580f61630813672b2f2a77a5a177bfc9651b37": true, // v5
	"b62adaa5dc09d1100c9d565d49c041191b3953b50a9e0b0bd8209b0e0513de20": true, // v6
	"21cf78f2e3e76699656d19e598b561279246869ca943e2bdc286b5828f9cc8b7": true, // v7
	"bd0a9a5d8e75e2e986fa1716131c074940d57fab37924f9bee91841eea9b32e1": true, // v8
	"78976ccd201e7ff9e64dfd3c83251766b5731effc8695eeabf2bb64e36119b58": true, // v9
	"6ab3045ecfc3a1fdc340c4160ff8d509b0f4ed13d40e8e7ddf63ee5d8d913499": true, // v10
	"e705e73a071af3d17eaf1ee531e59229ee89214b8de415beb314aa6e76f55466": true, // v11
	"1d0c7edace1efecbcb7124062784a79ba2b1055de0f6dae9605e78bed98b2e4c": true, // v12
	"4b3bb69288de2fc1ba8671ffddf60b955e47c15ddcf08054e24ce10de5f717d0": true, // v13
	"93c66611a8212a6bbcdaac4a9d8e5f139407e70143574e6bb0b8e46b30b7ce89": true, // v14
	"023506befee210455bec25af606e3955333ff28aac75c0e819a6059de28ff51e": true, // v15
}

//go:embed assets/panel-design-theme.css
var builtInPanelCSS string

// PanelCustomCSS is public styling configured by an administrator.
type PanelCustomCSS struct {
	Enabled bool                 `json:"enabled"`
	Files   []PanelCustomCSSFile `json:"files"`
	CSS     string               `json:"css,omitempty"` // Legacy single-file setting.
	Version int                  `json:"version,omitempty"`
}

type PanelCustomCSSFile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	CSS     string `json:"css"`
}

const (
	MaxPanelCustomCSSBytes      = 256 * 1024
	MaxPanelCustomCSSTotalBytes = 1024 * 1024
	MaxPanelCustomCSSFiles      = 64
)

var panelCSSFileID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func normalizePanelCustomCSS(settings PanelCustomCSS) PanelCustomCSS {
	if settings.Files == nil {
		settings.Files = []PanelCustomCSSFile{}
		if settings.CSS != "" {
			settings.Files = append(settings.Files, PanelCustomCSSFile{ID: "legacy", Name: "原有样式.css", Enabled: true, CSS: settings.CSS})
		}
	}
	settings.CSS = ""
	for index := range settings.Files {
		file := &settings.Files[index]
		if file.ID != builtInPanelCSSID {
			continue
		}
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(file.CSS)))
		if previousBuiltInPanelCSSHashes[hash] {
			// Upgrade only the exact old preset; preserve any user edits and its enabled state.
			file.CSS = builtInPanelCSS
		}
	}
	if settings.Version < 2 && len(settings.Files) < MaxPanelCustomCSSFiles {
		found := false
		for _, file := range settings.Files {
			found = found || file.ID == builtInPanelCSSID
		}
		if !found {
			settings.Files = append(settings.Files, PanelCustomCSSFile{ID: builtInPanelCSSID, Name: "内建主题（深色与浅色）.css", Enabled: false, CSS: builtInPanelCSS})
		}
	}
	settings.Version = 2
	return settings
}

func (s *SettingService) GetPanelCustomCSS(ctx context.Context) (PanelCustomCSS, error) {
	value, err := s.settingRepo.GetValue(ctx, panelCustomCSSKey)
	if errors.Is(err, ErrSettingNotFound) {
		return normalizePanelCustomCSS(PanelCustomCSS{}), nil
	}
	if err != nil {
		return PanelCustomCSS{}, fmt.Errorf("get panel custom CSS: %w", err)
	}
	var settings PanelCustomCSS
	if err := json.Unmarshal([]byte(value), &settings); err != nil {
		return PanelCustomCSS{}, fmt.Errorf("decode panel custom CSS: %w", err)
	}
	return normalizePanelCustomCSS(settings), nil
}

func (s *SettingService) UpdatePanelCustomCSS(ctx context.Context, settings PanelCustomCSS) error {
	if settings.Files != nil {
		// A modern client explicitly controls the list, including removing the preset.
		settings.Version = 2
	}
	settings = normalizePanelCustomCSS(settings)
	if len(settings.Files) > MaxPanelCustomCSSFiles {
		return infraerrors.BadRequest("INVALID_PANEL_CSS", "at most 64 CSS files are allowed")
	}
	seen := make(map[string]bool, len(settings.Files))
	total := 0
	for _, file := range settings.Files {
		if !panelCSSFileID.MatchString(file.ID) || seen[file.ID] || !utf8.ValidString(file.Name) || strings.TrimSpace(file.Name) == "" || utf8.RuneCountInString(file.Name) > 120 || !utf8.ValidString(file.CSS) || len(file.CSS) > MaxPanelCustomCSSBytes {
			return infraerrors.BadRequest("INVALID_PANEL_CSS", "invalid CSS file ID, name, content, or file size")
		}
		seen[file.ID] = true
		total += len(file.CSS)
	}
	if total > MaxPanelCustomCSSTotalBytes {
		return infraerrors.BadRequest("INVALID_PANEL_CSS", "CSS files exceed the total size limit of 1 MiB")
	}
	value, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode panel custom CSS: %w", err)
	}
	if err := s.settingRepo.Set(ctx, panelCustomCSSKey, string(value)); err != nil {
		return fmt.Errorf("save panel custom CSS: %w", err)
	}
	return nil
}
