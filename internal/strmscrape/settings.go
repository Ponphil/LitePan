package strmscrape

import (
	"context"
	"strconv"
	"strings"

	"litepan/internal/mediaorganize"
	"litepan/internal/settings"
)

func (s *Service) GetSettings() Settings {
	writeMode := WriteModeMissingOnly
	if s.settings != nil {
		if v := strings.TrimSpace(s.settings.String(settings.KeyStrmScrapeWriteMode)); v != "" {
			writeMode = normalizeWriteMode(v)
		}
	}
	out := Settings{WriteMode: writeMode}
	if s.settings == nil {
		return out
	}
	enriched := mediaorganize.PlannerSettings(s.settings)
	out.TmdbAPIKey = mediaorganize.PlannerTMDBAPIKey(enriched)
	out.TmdbLanguage = mediaorganize.PlannerTMDBLanguage(enriched)
	out.TmdbAPIHost = mediaorganize.PlannerTMDBAPIHost(enriched)
	out.TmdbImageHost = mediaorganize.PlannerTMDBImageHost(enriched)
	out.TmdbRequestIntervalMS, _ = enriched[settings.KeyMOTmdbRequestIntervalMS].(int)
	out.EpisodeInfo = s.settings.Bool(settings.KeyStrmScrapeEpisodeInfo)
	out.Fanart = s.settings.Bool(settings.KeyStrmScrapeFanart)
	out.Actors = s.settings.Bool(settings.KeyStrmScrapeActors)
	out.ClearLogo = s.settings.Bool(settings.KeyStrmScrapeClearLogo)
	proxy := mediaorganize.TmdbProxyFromSettings(enriched)
	out.ProxyEnabled = proxy.Enabled
	out.ProxyURL = proxy.URL
	out.ProxyUsername = proxy.Username
	out.ProxyPassword = proxy.Password
	return out
}

func (s *Service) UpdateSettings(ctx context.Context, in Settings) error {
	if s.settings == nil {
		return nil
	}
	payload := map[string]string{
		settings.KeyStrmScrapeWriteMode:   normalizeWriteMode(in.WriteMode),
		settings.KeyStrmScrapeEpisodeInfo: strconv.FormatBool(in.EpisodeInfo),
		settings.KeyStrmScrapeFanart:      strconv.FormatBool(in.Fanart),
		settings.KeyStrmScrapeActors:      strconv.FormatBool(in.Actors),
		settings.KeyStrmScrapeClearLogo:   strconv.FormatBool(in.ClearLogo),
	}
	if lang := strings.TrimSpace(in.TmdbLanguage); lang != "" {
		payload[settings.KeyMOTmdbLanguage] = lang
	}
	if key := strings.TrimSpace(in.TmdbAPIKey); key != "" {
		payload[settings.KeyMOTmdbAPIKey] = key
	}
	payload[settings.KeyMOTmdbAPIHost] = strings.TrimSpace(in.TmdbAPIHost)
	payload[settings.KeyMOTmdbImageHost] = strings.TrimSpace(in.TmdbImageHost)
	if in.TmdbRequestIntervalMS > 0 {
		payload[settings.KeyMOTmdbRequestIntervalMS] = strconv.Itoa(in.TmdbRequestIntervalMS)
	}
	if in.ProxyEnabled {
		payload[settings.KeyMOProxyEnabled] = "true"
	} else {
		payload[settings.KeyMOProxyEnabled] = "false"
	}
	payload[settings.KeyMOProxyURL] = strings.TrimSpace(in.ProxyURL)
	payload[settings.KeyMOProxyUsername] = strings.TrimSpace(in.ProxyUsername)
	if pwd := strings.TrimSpace(in.ProxyPassword); pwd != "" {
		payload[settings.KeyMOProxyPassword] = pwd
	}
	return s.settings.Update(ctx, payload)
}

func normalizeWriteMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case WriteModeOverwrite:
		return WriteModeOverwrite
	default:
		return WriteModeMissingOnly
	}
}
