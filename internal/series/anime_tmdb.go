package series

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const tmdbAnimationGenreID = 16

// detectSeriesType infers the series type from TMDB details. Japanese
// animation is treated as anime so it gets release-style season segmentation.
func detectSeriesType(details map[string]interface{}) SeriesType {
	animation := false
	if genres, ok := details["genres"].([]interface{}); ok {
		for _, g := range genres {
			gm, ok := g.(map[string]interface{})
			if !ok {
				continue
			}
			if getInt(gm, "id") == tmdbAnimationGenreID || strings.EqualFold(getString(gm, "name"), "Animation") {
				animation = true
				break
			}
		}
	}
	if !animation {
		return TypeStandard
	}
	if strings.EqualFold(getString(details, "original_language"), "ja") {
		return TypeAnime
	}
	if countries, ok := details["origin_country"].([]interface{}); ok {
		for _, c := range countries {
			if cs, ok := c.(string); ok && strings.EqualFold(cs, "JP") {
				return TypeAnime
			}
		}
	}
	return TypeStandard
}

// TMDB episode group types, in order of preference for season segmentation.
// 6 = Production, 7 = TV, 1 = Original air date.
var tmdbSeasonGroupTypes = []int{6, 7, 1}

var groupSeasonRe = regexp.MustCompile(`(?i)\bseason\s*(\d+)`)

// tmdbSeasonGroupEpisodes returns episodes from a TMDB episode group that
// splits the series into more seasons than TMDB's default numbering (e.g. a
// multi-cour anime TMDB lists as a single season). It returns nil when no such
// group exists, so callers fall back to the default TMDB seasons.
func (s *service) tmdbSeasonGroupEpisodes(ctx context.Context, tmdbID string, details map[string]interface{}) []ProviderEpisode {
	if tmdbID == "" {
		return nil
	}
	body, err := s.tmdbGet(ctx, fmt.Sprintf("https://api.themoviedb.org/3/tv/%s/episode_groups", tmdbID))
	if err != nil {
		slog.Default().Warn("series: tmdb episode groups fetch failed", "tmdb_id", tmdbID, "error", err)
		return nil
	}
	var list struct {
		Results []struct {
			ID         string `json:"id"`
			Type       int    `json:"type"`
			GroupCount int    `json:"group_count"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil
	}

	defaultSeasons := countRegularTMDBSeasons(details)
	for _, groupType := range tmdbSeasonGroupTypes {
		for _, g := range list.Results {
			if g.Type != groupType || g.GroupCount < 2 {
				continue
			}
			eps, err := s.fetchTMDBEpisodeGroup(ctx, g.ID)
			if err != nil {
				slog.Default().Warn("series: tmdb episode group fetch failed", "group_id", g.ID, "error", err)
				continue
			}
			if countRegularSeasons(eps) > defaultSeasons {
				return eps
			}
		}
	}
	return nil
}

func (s *service) fetchTMDBEpisodeGroup(ctx context.Context, groupID string) ([]ProviderEpisode, error) {
	body, err := s.tmdbGet(ctx, fmt.Sprintf("https://api.themoviedb.org/3/tv/episode_group/%s", groupID))
	if err != nil {
		return nil, err
	}
	var data struct {
		Groups []struct {
			Name     string `json:"name"`
			Order    int    `json:"order"`
			Episodes []struct {
				Name      string `json:"name"`
				Overview  string `json:"overview"`
				AirDate   string `json:"air_date"`
				Runtime   int    `json:"runtime"`
				StillPath string `json:"still_path"`
				Order     int    `json:"order"`
			} `json:"episodes"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("series: parse tmdb episode group: %w", err)
	}

	// Unnamed groups fall back to their order; shift a zero-based order so a
	// regular season never lands on season 0 (specials).
	offset := 0
	for _, g := range data.Groups {
		if g.Order == 0 && !isSpecialsGroup(g.Name) && groupSeasonRe.FindStringSubmatch(g.Name) == nil {
			offset = 1
			break
		}
	}

	var out []ProviderEpisode
	absolute := 0
	sort.SliceStable(data.Groups, func(i, j int) bool { return data.Groups[i].Order < data.Groups[j].Order })
	for _, g := range data.Groups {
		season := g.Order + offset
		if m := groupSeasonRe.FindStringSubmatch(g.Name); m != nil {
			season, _ = strconv.Atoi(m[1])
		} else if isSpecialsGroup(g.Name) {
			season = 0
		}
		eps := g.Episodes
		sort.SliceStable(eps, func(i, j int) bool { return eps[i].Order < eps[j].Order })
		for i, ep := range eps {
			pe := ProviderEpisode{
				SeasonNumber:  season,
				EpisodeNumber: i + 1,
				Runtime:       ep.Runtime,
				Title:         ep.Name,
				Overview:      ep.Overview,
				AirDate:       ep.AirDate,
				StillPath:     ep.StillPath,
			}
			if season > 0 {
				absolute++
				pe.AbsoluteNumber = absolute
			}
			out = append(out, pe)
		}
	}
	return out, nil
}

func isSpecialsGroup(name string) bool {
	return strings.Contains(strings.ToLower(name), "special")
}

func countRegularTMDBSeasons(details map[string]interface{}) int {
	n := 0
	if seasons, ok := details["seasons"].([]interface{}); ok {
		for _, sRaw := range seasons {
			if sm, ok := sRaw.(map[string]interface{}); ok && getInt(sm, "season_number") > 0 {
				n++
			}
		}
	}
	return n
}

func countRegularSeasons(eps []ProviderEpisode) int {
	seen := map[int]bool{}
	for _, ep := range eps {
		if ep.SeasonNumber > 0 {
			seen[ep.SeasonNumber] = true
		}
	}
	return len(seen)
}
