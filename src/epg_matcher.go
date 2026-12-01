package src

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// XMLTVIndexedChannel stores pre-normalized lookup data for an XMLTV channel.
type XMLTVIndexedChannel struct {
	File             string
	ID               string
	DisplayName      string
	AllDisplayNames  []string
	Icon             string
	UpcomingPrograms int
	TotalPrograms    int
	NormalizedNames  []NormalizedChannel
}

// XMLTVSourceIndex indexes a single XMLTV file for fast 5-tier lookups.
type XMLTVSourceIndex struct {
	File               string
	ProviderID         string // non-empty if managed by an Xtream provider
	IsXtreamManaged    bool
	ChannelsByLowerID  map[string]*XMLTVIndexedChannel
	ChannelsByNormName map[string][]*XMLTVIndexedChannel
	AllChannels        []*XMLTVIndexedChannel
}

// EPGMatchIndex holds indexed XMLTV sources for a buildXEPG pass.
type EPGMatchIndex struct {
	Sources map[string]*XMLTVSourceIndex // keyed by XMLTV filename (e.g. "Xabc.xml")
}

// EPGMatchResult describes the outcome of matching one channel across prioritized XMLTV sources.
type EPGMatchResult struct {
	Matched      bool
	XMLTVFile    string
	XMLTVID      string
	DisplayName  string
	Source       string  // "epg_channel_id" | "tvg_id" | "exact_name" | "fuzzy" | "dummy"
	Confidence   float64 // 0.0 - 1.0
	Suggestion   *EpgReviewSuggestion
}

// NormalizedChannel contains cleaned text and extracted guardrails.
type NormalizedChannel struct {
	BaseName  string
	Tokens    []string
	Region    string
	Timeshift string
	Numbers   []string
}

var (
	// Common country / region prefixes & suffixes in IPTV channel names
	regionAliases = map[string]string{
		"us": "us", "usa": "us", "united states": "us",
		"ca": "ca", "can": "ca", "canada": "ca", "qc": "qc", "quebec": "qc",
		"uk": "uk", "gb": "uk", "gbr": "uk", "britain": "uk",
		"fr": "fr", "fra": "fr", "france": "fr",
		"de": "de", "ger": "de", "deu": "de", "germany": "de",
		"es": "es", "esp": "es", "spain": "es",
		"it": "it", "ita": "it", "italy": "it",
		"au": "au", "aus": "au", "australia": "au",
		"nl": "nl", "nld": "nl",
		"br": "br", "bra": "br",
		"mx": "mx", "mex": "mx",
		"in": "in", "ind": "in",
		"ie": "ie", "ire": "ie",
		"intl": "intl", "international": "intl", "world": "intl",
	}

	noiseTokens = map[string]struct{}{
		"hd": {}, "fhd": {}, "uhd": {}, "4k": {}, "8k": {}, "sd": {}, "hq": {}, "lq": {},
		"hevc": {}, "h265": {}, "h264": {}, "x265": {}, "x264": {},
		"1080p": {}, "1080i": {}, "720p": {}, "576p": {}, "480p": {},
		"60fps": {}, "50fps": {}, "30fps": {}, "raw": {}, "vip": {},
		"backup": {}, "bk": {}, "low": {}, "high": {}, "multi": {}, "tv": {},
	}

	wordNumberMap = map[string]string{
		"one": "1", "two": "2", "three": "3", "four": "4", "five": "5",
		"six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10",
		"i": "1", "ii": "2", "iii": "3", "iv": "4",
	}

	timeshiftMap = map[string]string{
		"+1": "+1", "+2": "+2", "+3": "+3", "-1": "-1",
		"east": "east", "est": "east",
		"west": "west", "pst": "west", "pacific": "west",
		"central": "central", "mountain": "mountain", "atlantic": "atlantic",
	}

	leadRegionRe    = regexp.MustCompile(`(?i)^\s*[\[\(]?\s*([a-z]{2,3})\s*[\]\)]?\s*[:|\-/>]+\s*`)
	trailBracketRe  = regexp.MustCompile(`[\[\(]([^\]\)]+)[\]\)]`)
	timeshiftPlusRe = regexp.MustCompile(`(?i)(?:^|\s)([+-][1-9])(?:\s|$)`)
	alphaNumSplitRe = regexp.MustCompile(`^([a-z]+)(\d+)$`)
	nonAlnumRe      = regexp.MustCompile(`[^a-z0-9\s]+`)
	multiSpaceRe    = regexp.MustCompile(`\s+`)
)

// Global EPG match index built during createXEPGMapping().
var currentEPGMatchIndex = &EPGMatchIndex{Sources: map[string]*XMLTVSourceIndex{}}

// stripDiacritics folds accents (e.g., "Télé-Québec" -> "Tele-Quebec").
func stripDiacritics(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	res, _, err := transform.String(t, s)
	if err != nil {
		return s
	}
	return res
}

// NormalizeChannelName normalizes an IPTV or XMLTV channel name and extracts guardrails.
func NormalizeChannelName(raw string) NormalizedChannel {
	s := stripDiacritics(strings.TrimSpace(raw))
	out := NormalizedChannel{}

	// 1. Extract leading country/region prefix like "CA | TVA HD", "US: ESPN 2", "[UK] BBC One"
	if m := leadRegionRe.FindStringSubmatchIndex(s); m != nil {
		code := strings.ToLower(strings.TrimSpace(s[m[2]:m[3]]))
		if canon, ok := regionAliases[code]; ok {
			out.Region = canon
			s = strings.TrimSpace(s[m[1]:])
		}
	}

	// 2. Inspect bracketed tags like "(US)", "[FHD]", "(East)", "(+1)"
	s = trailBracketRe.ReplaceAllStringFunc(s, func(match string) string {
		inner := strings.ToLower(strings.TrimSpace(match[1 : len(match)-1]))
		if inner == "" {
			return " "
		}
		if canon, ok := regionAliases[inner]; ok {
			if out.Region == "" {
				out.Region = canon
			}
			return " "
		}
		if ts, ok := timeshiftMap[inner]; ok {
			if out.Timeshift == "" {
				out.Timeshift = ts
			}
			return " "
		}
		if _, isNoise := noiseTokens[inner]; isNoise {
			return " "
		}
		return " " + inner + " "
	})

	// 3. Extract +1 / +2 timeshift markers before punctuation removal
	if m := timeshiftPlusRe.FindStringSubmatch(s); len(m) == 2 {
		if out.Timeshift == "" {
			out.Timeshift = strings.ToLower(m[1])
		}
		s = timeshiftPlusRe.ReplaceAllString(s, " ")
	}

	s = strings.ToLower(s)
	s = nonAlnumRe.ReplaceAllString(s, " ")
	s = multiSpaceRe.ReplaceAllString(strings.TrimSpace(s), " ")

	rawTokens := strings.Fields(s)
	cleanTokens := make([]string, 0, len(rawTokens))
	numSet := make(map[string]struct{})

	for idx, tok := range rawTokens {
		// Check noise tags first (4k, 1080p, 60fps, hd, fhd, etc.)
		if _, isNoise := noiseTokens[tok]; isNoise {
			continue
		}
		// Leading or trailing short region codes (e.g. "CNN US", "BBC UK", "CNN International")
		// Never strip full place names like "quebec", "canada", "france" that are part of channel titles (e.g. "Tele-Quebec", "Radio-Canada")
		if canon, ok := regionAliases[tok]; ok {
			isShortCode := len(tok) <= 3 || canon == "intl"
			if isShortCode && (idx == 0 || idx == len(rawTokens)-1 || canon == "intl") {
				if out.Region == "" {
					out.Region = canon
				}
				continue
			}
		}
		// Timeshift words ("east", "west", "pacific")
		if ts, ok := timeshiftMap[tok]; ok {
			if idx == len(rawTokens)-1 || idx == len(rawTokens)-2 {
				if out.Timeshift == "" {
					out.Timeshift = ts
				}
				continue
			}
		}
		// Split combined alnum like "espn2" -> "espn" + "2" (avoiding known codecs already filtered)
		if m := alphaNumSplitRe.FindStringSubmatch(tok); len(m) == 3 {
			wordPart, numPart := m[1], m[2]
			if _, isNoise := noiseTokens[wordPart]; !isNoise {
				cleanTokens = append(cleanTokens, wordPart, numPart)
				numSet[numPart] = struct{}{}
				continue
			}
		}
		// Pure number token (e.g. "2" in "ESPN 2")
		if isDigits(tok) {
			cleanTokens = append(cleanTokens, tok)
			numSet[tok] = struct{}{}
			continue
		}
		// Spelled-out trailing channel numbers ("BBC One" -> "bbc 1")
		if num, ok := wordNumberMap[tok]; ok && idx > 0 {
			cleanTokens = append(cleanTokens, num)
			numSet[num] = struct{}{}
			continue
		}

		cleanTokens = append(cleanTokens, tok)
	}

	numbers := make([]string, 0, len(numSet))
	for n := range numSet {
		numbers = append(numbers, n)
	}
	sort.Strings(numbers)

	out.Tokens = cleanTokens
	out.BaseName = strings.Join(cleanTokens, " ")
	out.Numbers = numbers
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// GuardrailsCompatible verifies that region, timeshift, and channel numbers do not conflict.
func GuardrailsCompatible(a, b NormalizedChannel) bool {
	// 1. Channel numbers MUST match exactly ("ESPN 2" must never match "ESPN" or "ESPN 3")
	if len(a.Numbers) != len(b.Numbers) {
		return false
	}
	for i := range a.Numbers {
		if a.Numbers[i] != b.Numbers[i] {
			return false
		}
	}

	// 2. Timeshift guardrails
	if a.Timeshift != "" && b.Timeshift != "" && a.Timeshift != b.Timeshift {
		return false
	}
	// "+1" / "+2" should never match a non-timeshifted channel
	if strings.HasPrefix(a.Timeshift, "+") != strings.HasPrefix(b.Timeshift, "+") {
		return false
	}

	// 3. Region guardrails
	if a.Region != "" && b.Region != "" && !regionsCompatible(a.Region, b.Region) {
		return false
	}
	// If one explicitly says "intl" (International/World) and the other has a country or no intl tag, guard against mismatch
	if (a.Region == "intl") != (b.Region == "intl") {
		return false
	}

	return true
}

func regionsCompatible(r1, r2 string) bool {
	if r1 == r2 {
		return true
	}
	// Quebec is a subset of Canada
	if (r1 == "qc" && r2 == "ca") || (r1 == "ca" && r2 == "qc") {
		return true
	}
	return false
}

// FuzzyChannelScore computes a [0.0, 1.0] similarity score between two normalized channels.
func FuzzyChannelScore(a, b NormalizedChannel) float64 {
	if a.BaseName == "" || b.BaseName == "" {
		return 0
	}
	if !GuardrailsCompatible(a, b) {
		return 0
	}
	if a.BaseName == b.BaseName {
		return 1.0
	}

	jw := jaroWinkler(a.BaseName, b.BaseName)
	jaccard := tokenDiceSimilarity(a.Tokens, b.Tokens)

	// Weighted blend emphasizing both character prefix similarity and token overlap
	score := 0.55*jw + 0.45*jaccard

	// Slight bonus when both explicitly agree on region
	if a.Region != "" && b.Region != "" && regionsCompatible(a.Region, b.Region) {
		score = math.Min(0.99, score+0.03)
	}

	return score
}

func tokenDiceSimilarity(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	setA := make(map[string]struct{}, len(a))
	for _, t := range a {
		setA[t] = struct{}{}
	}
	setB := make(map[string]struct{}, len(b))
	for _, t := range b {
		setB[t] = struct{}{}
	}
	inter := 0
	for t := range setA {
		if _, ok := setB[t]; ok {
			inter++
		}
	}
	return (2.0 * float64(inter)) / float64(len(setA)+len(setB))
}

func jaroWinkler(s1, s2 string) float64 {
	r1 := []rune(s1)
	r2 := []rune(s2)
	l1, l2 := len(r1), len(r2)
	if l1 == 0 && l2 == 0 {
		return 1.0
	}
	if l1 == 0 || l2 == 0 {
		return 0.0
	}

	matchDist := maxInt(l1, l2)/2 - 1
	if matchDist < 0 {
		matchDist = 0
	}

	m1 := make([]bool, l1)
	m2 := make([]bool, l2)
	matches := 0

	for i := 0; i < l1; i++ {
		start := maxInt(0, i-matchDist)
		end := minInt(i+matchDist+1, l2)
		for j := start; j < end; j++ {
			if m2[j] || r1[i] != r2[j] {
				continue
			}
			m1[i] = true
			m2[j] = true
			matches++
			break
		}
	}
	if matches == 0 {
		return 0.0
	}

	transpositions := 0
	k := 0
	for i := 0; i < l1; i++ {
		if !m1[i] {
			continue
		}
		for !m2[k] {
			k++
		}
		if r1[i] != r2[k] {
			transpositions++
		}
		k++
	}

	m := float64(matches)
	jaro := (m/float64(l1) + m/float64(l2) + (m-float64(transpositions)/2.0)/m) / 3.0

	prefix := 0
	maxPrefix := minInt(4, minInt(l1, l2))
	for i := 0; i < maxPrefix; i++ {
		if r1[i] == r2[i] {
			prefix++
		} else {
			break
		}
	}

	return jaro + float64(prefix)*0.1*(1.0-jaro)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ParseXMLTVTime parses XMLTV timestamps like "20261201140000 +0000" or "20261201140000".
func ParseXMLTVTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	layouts := []string{
		"20060102150405 -0700",
		"20060102150405-0700",
		"20060102150405",
		"200601021504 -0700",
		"200601021504",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// IndexXMLTVSource builds an XMLTVSourceIndex with upcoming program counts and normalized names.
func IndexXMLTVSource(filename string, xmltv *XMLTV, now time.Time) *XMLTVSourceIndex {
	idx := &XMLTVSourceIndex{
		File:               filename,
		ChannelsByLowerID:  make(map[string]*XMLTVIndexedChannel, len(xmltv.Channel)),
		ChannelsByNormName: make(map[string][]*XMLTVIndexedChannel, len(xmltv.Channel)),
		AllChannels:        make([]*XMLTVIndexedChannel, 0, len(xmltv.Channel)),
	}

	// Check whether this XMLTV belongs to an Xtream provider
	fileID := strings.TrimSuffix(filename, filepath.Ext(filename))
	if Settings.Files.XMLTV != nil {
		if raw, ok := Settings.Files.XMLTV[fileID].(map[string]interface{}); ok {
			if managed, ok := raw["xtream.managed"].(bool); ok && managed {
				idx.IsXtreamManaged = true
			}
			if pid, ok := raw["xtream.provider.id"].(string); ok {
				idx.ProviderID = pid
			}
		}
	}

	// Count total & upcoming programs per channel ID
	totalCounts := make(map[string]int, len(xmltv.Channel))
	upcomingCounts := make(map[string]int, len(xmltv.Channel))
	cutoff := now.Add(-15 * time.Minute)
	for _, p := range xmltv.Program {
		if p == nil || p.Channel == "" {
			continue
		}
		totalCounts[p.Channel]++
		if stopTime, ok := ParseXMLTVTime(p.Stop); ok {
			if stopTime.After(cutoff) {
				upcomingCounts[p.Channel]++
			}
		} else if startTime, ok := ParseXMLTVTime(p.Start); ok {
			if startTime.After(cutoff) {
				upcomingCounts[p.Channel]++
			}
		}
	}

	for _, c := range xmltv.Channel {
		if c == nil || strings.TrimSpace(c.ID) == "" {
			continue
		}
		displayNames := make([]string, 0, len(c.DisplayName))
		normNames := make([]NormalizedChannel, 0, len(c.DisplayName))
		for _, dn := range c.DisplayName {
			val := strings.TrimSpace(dn.Value)
			if val == "" {
				continue
			}
			displayNames = append(displayNames, val)
			normNames = append(normNames, NormalizeChannelName(val))
		}
		primaryDN := c.ID
		if len(displayNames) > 0 {
			primaryDN = displayNames[0]
		}

		entry := &XMLTVIndexedChannel{
			File:             filename,
			ID:               c.ID,
			DisplayName:      primaryDN,
			AllDisplayNames:  displayNames,
			Icon:             c.Icon.Src,
			UpcomingPrograms: upcomingCounts[c.ID],
			TotalPrograms:    totalCounts[c.ID],
			NormalizedNames:  normNames,
		}

		idx.ChannelsByLowerID[strings.ToLower(strings.TrimSpace(c.ID))] = entry
		idx.AllChannels = append(idx.AllChannels, entry)

		seenNorm := make(map[string]struct{}, len(normNames))
		for _, nn := range normNames {
			if nn.BaseName == "" {
				continue
			}
			if _, dup := seenNorm[nn.BaseName]; dup {
				continue
			}
			seenNorm[nn.BaseName] = struct{}{}
			idx.ChannelsByNormName[nn.BaseName] = append(idx.ChannelsByNormName[nn.BaseName], entry)
		}
	}

	return idx
}

// ResolveEPGSourceOrder determines the ordered list of XMLTV filenames to evaluate for a channel.
func (idx *EPGMatchIndex) ResolveEPGSourceOrder(ch XEPGChannelStruct) []string {
	if idx == nil || len(idx.Sources) == 0 {
		return nil
	}

	ownXMLTVFile := ""
	if ch.XtreamProviderID != "" {
		if p, ok := Settings.Files.Xtream[ch.XtreamProviderID]; ok && p != nil && p.XMLTVID != "" {
			candidate := p.XMLTVID + ".xml"
			if _, exists := idx.Sources[candidate]; exists {
				ownXMLTVFile = candidate
			}
		}
	}

	ordered := make([]string, 0, len(idx.Sources))
	added := make(map[string]struct{}, len(idx.Sources))
	addIfExists := func(file string) {
		if file == "" {
			return
		}
		if !strings.HasSuffix(file, ".xml") {
			file = file + ".xml"
		}
		if _, ok := idx.Sources[file]; !ok {
			return
		}
		if _, dup := added[file]; dup {
			return
		}
		added[file] = struct{}{}
		ordered = append(ordered, file)
	}

	// 1. Honor explicit user-configured EPG source priority order
	if len(Settings.EpgSourcePriority) > 0 {
		for _, entry := range Settings.EpgSourcePriority {
			if entry == "provider-own" {
				addIfExists(ownXMLTVFile)
			} else {
				addIfExists(entry)
			}
		}
	} else {
		// Default: provider's own xmltv.php first
		addIfExists(ownXMLTVFile)
	}

	// 2. Append remaining external XMLTV sources first, then other Xtream-managed XMLTVs (deterministic sort)
	externalFiles := make([]string, 0)
	otherXtreamFiles := make([]string, 0)
	for file, src := range idx.Sources {
		if _, already := added[file]; already {
			continue
		}
		if src.IsXtreamManaged {
			otherXtreamFiles = append(otherXtreamFiles, file)
		} else {
			externalFiles = append(externalFiles, file)
		}
	}
	sort.Strings(externalFiles)
	sort.Strings(otherXtreamFiles)

	ordered = append(ordered, externalFiles...)
	ordered = append(ordered, otherXtreamFiles...)
	return ordered
}

// MatchChannel executes the 5-tier intelligent EPG matching hierarchy across prioritized XMLTV sources.
// Manual mappings (XMappingLocked || XMappingSource == "manual") are never overwritten.
func (idx *EPGMatchIndex) MatchChannel(ch XEPGChannelStruct) EPGMatchResult {
	// Tier 5 protection: never silently overwrite a manual mapping
	if ch.XMappingLocked || ch.XMappingSource == "manual" {
		return EPGMatchResult{
			Matched:    ch.XmltvFile != "" && ch.XmltvFile != "-" && ch.XMapping != "" && ch.XMapping != "-",
			XMLTVFile:  ch.XmltvFile,
			XMLTVID:    ch.XMapping,
			Source:     "manual",
			Confidence: 1.0,
		}
	}

	autoThreshold := Settings.EpgFuzzyAutoThreshold
	if autoThreshold <= 0 {
		autoThreshold = 0.90
	}
	reviewThreshold := Settings.EpgFuzzyReviewThreshold
	if reviewThreshold <= 0 {
		reviewThreshold = 0.70
	}

	sources := idx.ResolveEPGSourceOrder(ch)
	chNorm := NormalizeChannelName(ch.Name)
	epgIDLower := strings.ToLower(strings.TrimSpace(ch.XtreamEPGChannelID))
	tvgIDLower := strings.ToLower(strings.TrimSpace(ch.TvgID))
	// Ignore synthetic fallback tvg-id like "XCxxxx-12345"
	if ch.XtreamProviderID != "" && strings.HasPrefix(tvgIDLower, strings.ToLower(ch.XtreamProviderID)+"-") {
		tvgIDLower = ""
	}

	var zeroProgFallback *EPGMatchResult
	var bestSuggestion *EpgReviewSuggestion

	recordZeroFallback := func(res EPGMatchResult) {
		if zeroProgFallback == nil {
			cp := res
			zeroProgFallback = &cp
		}
	}

	for _, file := range sources {
		src := idx.Sources[file]
		if src == nil || len(src.AllChannels) == 0 {
			continue
		}

		// Tier 1: Exact epg_channel_id match
		if epgIDLower != "" {
			if cand, ok := src.ChannelsByLowerID[epgIDLower]; ok {
				res := EPGMatchResult{
					Matched:     true,
					XMLTVFile:   file,
					XMLTVID:     cand.ID,
					DisplayName: cand.DisplayName,
					Source:      "epg_channel_id",
					Confidence:  1.0,
				}
				if cand.UpcomingPrograms > 0 {
					return res
				}
				recordZeroFallback(res)
			}
		}

		// Tier 2: Exact tvg-id match
		if tvgIDLower != "" && tvgIDLower != epgIDLower {
			if cand, ok := src.ChannelsByLowerID[tvgIDLower]; ok {
				res := EPGMatchResult{
					Matched:     true,
					XMLTVFile:   file,
					XMLTVID:     cand.ID,
					DisplayName: cand.DisplayName,
					Source:      "tvg_id",
					Confidence:  1.0,
				}
				if cand.UpcomingPrograms > 0 {
					return res
				}
				recordZeroFallback(res)
			}
		}

		// Tier 3: Exact normalized channel name match (with guardrails)
		if chNorm.BaseName != "" {
			if cands, ok := src.ChannelsByNormName[chNorm.BaseName]; ok {
				var bestZero *XMLTVIndexedChannel
				for _, cand := range cands {
					compatible := false
					for _, nn := range cand.NormalizedNames {
						if nn.BaseName == chNorm.BaseName && GuardrailsCompatible(chNorm, nn) {
							compatible = true
							break
						}
					}
					if !compatible {
						continue
					}
					if cand.UpcomingPrograms > 0 {
						return EPGMatchResult{
							Matched:     true,
							XMLTVFile:   file,
							XMLTVID:     cand.ID,
							DisplayName: cand.DisplayName,
							Source:      "exact_name",
							Confidence:  1.0,
						}
					}
					if bestZero == nil {
						bestZero = cand
					}
				}
				if bestZero != nil {
					recordZeroFallback(EPGMatchResult{
						Matched:     true,
						XMLTVFile:   file,
						XMLTVID:     bestZero.ID,
						DisplayName: bestZero.DisplayName,
						Source:      "exact_name",
						Confidence:  1.0,
					})
				}
			}
		}

		// Tier 4: Fuzzy name matching (with region, timeshift, and channel-number guardrails)
		if chNorm.BaseName != "" {
			var bestAutoCand *XMLTVIndexedChannel
			bestAutoScore := 0.0
			var bestReviewCand *XMLTVIndexedChannel
			bestReviewScore := 0.0

			for _, cand := range src.AllChannels {
				topScore := 0.0
				for _, nn := range cand.NormalizedNames {
					sc := FuzzyChannelScore(chNorm, nn)
					if sc > topScore {
						topScore = sc
					}
				}
				if topScore >= autoThreshold {
					if cand.UpcomingPrograms > 0 && topScore > bestAutoScore {
						bestAutoScore = topScore
						bestAutoCand = cand
					} else if cand.UpcomingPrograms == 0 && bestAutoCand == nil && topScore > bestReviewScore {
						bestReviewScore = topScore
						bestReviewCand = cand
					}
				} else if topScore >= reviewThreshold && cand.UpcomingPrograms > 0 && topScore > bestReviewScore {
					bestReviewScore = topScore
					bestReviewCand = cand
				}
			}

			if bestAutoCand != nil {
				return EPGMatchResult{
					Matched:     true,
					XMLTVFile:   file,
					XMLTVID:     bestAutoCand.ID,
					DisplayName: bestAutoCand.DisplayName,
					Source:      "fuzzy",
					Confidence:  math.Round(bestAutoScore*1000) / 1000,
				}
			}
			if bestReviewCand != nil {
				conf := math.Round(bestReviewScore*1000) / 1000
				if bestSuggestion == nil || conf > bestSuggestion.Confidence {
					bestSuggestion = &EpgReviewSuggestion{
						XEPGID:               ch.XEPG,
						ChannelName:          ch.Name,
						ProviderName:         ch.FileM3UName,
						GroupTitle:           ch.GroupTitle,
						CandidateXMLTVFile:   file,
						CandidateXMLTVID:     bestReviewCand.ID,
						CandidateDisplayName: bestReviewCand.DisplayName,
						Confidence:           conf,
						Reason:               fmt.Sprintf("Fuzzy name match (%.0f%%)", conf*100),
					}
				}
			}
		}
	}

	// If every source that matched had 0 upcoming programs, fall back to the highest-priority zero-program match
	// (or Dummy EPG if enabled).
	if Settings.Dummy && Settings.DummyChannel != "" && zeroProgFallback == nil {
		return EPGMatchResult{
			Matched:    true,
			XMLTVFile:  "Threadfin Dummy",
			XMLTVID:    Settings.DummyChannel,
			Source:     "dummy",
			Confidence: 0.5,
			Suggestion: bestSuggestion,
		}
	}
	if zeroProgFallback != nil {
		zeroProgFallback.Suggestion = bestSuggestion
		return *zeroProgFallback
	}

	return EPGMatchResult{
		Matched:    false,
		Suggestion: bestSuggestion,
	}
}

func epgReviewQueuePath() string {
	return filepath.Join(System.Folder.Data, "epg_review_queue.json")
}

func saveEpgReviewQueue() {
	if Data.EpgReviewQueue == nil {
		Data.EpgReviewQueue = make(map[string]EpgReviewSuggestion)
	}
	raw, err := json.MarshalIndent(Data.EpgReviewQueue, "", "  ")
	if err == nil {
		_ = writeByteToFile(epgReviewQueuePath(), raw)
	}
}

func loadEpgReviewQueue() {
	raw, err := readByteFromFile(epgReviewQueuePath())
	if err != nil {
		Data.EpgReviewQueue = make(map[string]EpgReviewSuggestion)
		return
	}
	q := make(map[string]EpgReviewSuggestion)
	if json.Unmarshal(raw, &q) == nil {
		Data.EpgReviewQueue = q
	} else {
		Data.EpgReviewQueue = make(map[string]EpgReviewSuggestion)
	}
}

// HandleEpgSuggestionAction approves or rejects fuzzy EPG review queue items and locks approved items as manual.
func HandleEpgSuggestionAction(act EpgSuggestionAction) error {
	if Data.EpgReviewQueue == nil {
		loadEpgReviewQueue()
	}

	applyOne := func(xepgID string) {
		sugg, ok := Data.EpgReviewQueue[xepgID]
		if !ok {
			return
		}
		rawCh, exists := Data.XEPG.Channels[xepgID]
		if !exists {
			delete(Data.EpgReviewQueue, xepgID)
			return
		}
		var ch XEPGChannelStruct
		if err := json.Unmarshal([]byte(mapToJSON(rawCh)), &ch); err != nil {
			return
		}
		ch.XmltvFile = sugg.CandidateXMLTVFile
		ch.XMapping = sugg.CandidateXMLTVID
		ch.XActive = true
		ch.XMappingSource = "manual"
		ch.XMappingConfidence = 1.0
		ch.XMappingLocked = true
		Data.XEPG.Channels[xepgID] = ch
		delete(Data.EpgReviewQueue, xepgID)
	}

	switch act.Action {
	case "approve":
		if act.XEPGID != "" {
			applyOne(act.XEPGID)
		}
		for _, id := range act.XEPGIDs {
			applyOne(id)
		}
	case "approve_all":
		ids := make([]string, 0, len(Data.EpgReviewQueue))
		for id := range Data.EpgReviewQueue {
			ids = append(ids, id)
		}
		for _, id := range ids {
			applyOne(id)
		}
	case "reject":
		if act.XEPGID != "" {
			delete(Data.EpgReviewQueue, act.XEPGID)
		}
		for _, id := range act.XEPGIDs {
			delete(Data.EpgReviewQueue, id)
		}
	default:
		return fmt.Errorf("unknown epg suggestion action: %s", act.Action)
	}

	saveEpgReviewQueue()
	if err := saveMapToJSONFile(System.File.XEPG, Data.XEPG.Channels); err != nil {
		return err
	}
	createXMLTVFile()
	createM3UFile()
	return nil
}
