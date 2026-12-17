package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const panelCustomCSSKey = "panel_custom_css"

// PanelCustomCSS is public styling configured by an administrator.
type PanelCustomCSS struct {
	Enabled bool   `json:"enabled"`
	CSS     string `json:"css"`
}

const MaxPanelCustomCSSBytes = 256 * 1024

func (s *SettingService) GetPanelCustomCSS(ctx context.Context) (PanelCustomCSS, error) {
	value, err := s.settingRepo.GetValue(ctx, panelCustomCSSKey)
	if errors.Is(err, ErrSettingNotFound) {
		return PanelCustomCSS{}, nil
	}
	if err != nil {
		return PanelCustomCSS{}, fmt.Errorf("get panel custom CSS: %w", err)
	}
	var settings PanelCustomCSS
	if err := json.Unmarshal([]byte(value), &settings); err != nil {
		return PanelCustomCSS{}, fmt.Errorf("decode panel custom CSS: %w", err)
	}
	return settings, nil
}

func (s *SettingService) UpdatePanelCustomCSS(ctx context.Context, settings PanelCustomCSS) error {
	if len(settings.CSS) > MaxPanelCustomCSSBytes || !utf8.ValidString(settings.CSS) {
		return infraerrors.BadRequest("INVALID_PANEL_CSS", "CSS must be valid UTF-8 and at most 256 KiB")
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
