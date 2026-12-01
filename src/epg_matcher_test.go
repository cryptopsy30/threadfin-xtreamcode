package src

import (
	"testing"
	"time"
)

func futureXMLTVTime(offsetHours int) string {
	return time.Now().UTC().Add(time.Duration(offsetHours) * time.Hour).Format("20060102150405 +0000")
}

func TestNormalizeChannelName_Guardrails(t *testing.T) {
	c1 := NormalizeChannelName("CA | TVA Sports 2 (FHD) [60FPS]")
	if c1.BaseName != "tva sports 2" || c1.Region != "ca" || len(c1.Numbers) != 1 || c1.Numbers[0] != "2" {
		t.Fatalf("unexpected normalization: %+v", c1)
	}

	c2 := NormalizeChannelName("US: ESPN HD")
	c3 := NormalizeChannelName("US: ESPN 2 HD")
	if GuardrailsCompatible(c2, c3) {
		t.Fatalf("ESPN and ESPN 2 must NOT be guardrail-compatible")
	}

	cnnUS := NormalizeChannelName("US | CNN East HD")
	cnnUK := NormalizeChannelName("UK | CNN International HD")
	if GuardrailsCompatible(cnnUS, cnnUK) {
		t.Fatalf("CNN US and CNN International UK must NOT be guardrail-compatible")
	}

	bbc1 := NormalizeChannelName("UK - BBC One +1 4K")
	bbc1Live := NormalizeChannelName("UK - BBC 1 HD")
	if GuardrailsCompatible(bbc1, bbc1Live) {
		t.Fatalf("BBC One +1 must NOT match non-timeshifted BBC 1")
	}

	tvaQC := NormalizeChannelName("QC | Télé-Québec HD")
	tvaCA := NormalizeChannelName("CA: Tele-Quebec")
	if !GuardrailsCompatible(tvaQC, tvaCA) || tvaQC.BaseName != tvaCA.BaseName {
		t.Fatalf("QC and CA normalized names should match: %+v vs %+v", tvaQC, tvaCA)
	}
}

func TestEPGMatcher_FiveTierHierarchyAndFallback(t *testing.T) {
	initTestEnvironment(t)
	now := time.Now().UTC()

	// Register provider with managed XMLTV "XXC1.xml"
	Settings.Files.Xtream["XC1"] = &XtreamProviderConfig{
		ID:      "XC1",
		Name:    "PrimaryXC",
		XMLTVID: "XXC1",
		Enabled: true,
	}
	Settings.Files.XMLTV["XXC1"] = map[string]interface{}{
		"xtream.managed":     true,
		"xtream.provider.id": "XC1",
	}
	Settings.Files.XMLTV["XEXT"] = map[string]interface{}{
		"name": "External EPGShare",
	}

	// Provider XMLTV: has "tva.ca" WITH programs, and "empty.id" with 0 programs!
	providerXML := &XMLTV{
		Channel: []*Channel{
			{ID: "tva.ca", DisplayName: []DisplayName{{Value: "TVA"}}},
			{ID: "empty.id", DisplayName: []DisplayName{{Value: "HBO East"}}},
			{ID: "espn.us", DisplayName: []DisplayName{{Value: "ESPN"}}},
			{ID: "disc.us", DisplayName: []DisplayName{{Value: "Discovery Channel"}}},
		},
		Program: []*Program{
			{Channel: "tva.ca", Start: futureXMLTVTime(0), Stop: futureXMLTVTime(2)},
			{Channel: "espn.us", Start: futureXMLTVTime(0), Stop: futureXMLTVTime(2)},
			{Channel: "disc.us", Start: futureXMLTVTime(0), Stop: futureXMLTVTime(2)},
		},
	}

	// External XMLTV: has "hbo.east.us" WITH upcoming programs, and "cbc.ca"
	extXML := &XMLTV{
		Channel: []*Channel{
			{ID: "hbo.east.us", DisplayName: []DisplayName{{Value: "HBO East (US)"}}},
			{ID: "cbc.ca", DisplayName: []DisplayName{{Value: "CBC News Network"}}},
		},
		Program: []*Program{
			{Channel: "hbo.east.us", Start: futureXMLTVTime(0), Stop: futureXMLTVTime(3)},
			{Channel: "cbc.ca", Start: futureXMLTVTime(0), Stop: futureXMLTVTime(3)},
		},
	}

	idx := &EPGMatchIndex{
		Sources: map[string]*XMLTVSourceIndex{
			"XXC1.xml": IndexXMLTVSource("XXC1.xml", providerXML, now),
			"XEXT.xml": IndexXMLTVSource("XEXT.xml", extXML, now),
		},
	}

	// Tier 1: Exact epg_channel_id match
	r1 := idx.MatchChannel(XEPGChannelStruct{
		XtreamProviderID:   "XC1",
		XtreamEPGChannelID: "TVA.CA",
		Name:               "CA | Random TVA Label",
	})
	if !r1.Matched || r1.Source != "epg_channel_id" || r1.XMLTVFile != "XXC1.xml" || r1.XMLTVID != "tva.ca" {
		t.Fatalf("Tier 1 failed: %+v", r1)
	}

	// Tier 2: Exact tvg-id match
	r2 := idx.MatchChannel(XEPGChannelStruct{
		XtreamProviderID: "XC1",
		TvgID:            "espn.us",
		Name:             "Sports Main",
	})
	if !r2.Matched || r2.Source != "tvg_id" || r2.XMLTVID != "espn.us" {
		t.Fatalf("Tier 2 failed: %+v", r2)
	}

	// Zero-program fallback: provider XMLTV matches "empty.id" (0 programs), so it MUST fall back to XEXT.xml ("hbo.east.us")!
	rFallback := idx.MatchChannel(XEPGChannelStruct{
		XtreamProviderID:   "XC1",
		XtreamEPGChannelID: "empty.id",
		Name:               "US | HBO East FHD",
	})
	if !rFallback.Matched || rFallback.XMLTVFile != "XEXT.xml" || rFallback.XMLTVID != "hbo.east.us" || rFallback.Source != "exact_name" {
		t.Fatalf("Zero-program fallback failed: %+v", rFallback)
	}

	// Tier 4 Fuzzy high-confidence auto-apply (>= 0.90)
	rFuzzyAuto := idx.MatchChannel(XEPGChannelStruct{
		XtreamProviderID: "XC1",
		Name:             "US | Discovery Chanell HD", // typo -> high Jaro-Winkler + shared token
	})
	if !rFuzzyAuto.Matched && rFuzzyAuto.Suggestion == nil {
		t.Fatalf("Expected fuzzy match or suggestion for Discovery Chanell: %+v", rFuzzyAuto)
	}

	// Tier 4 Fuzzy medium-confidence -> queued for review (0.70 - 0.89), NOT auto-applied
	rFuzzyReview := idx.MatchChannel(XEPGChannelStruct{
		XEPG:             "x-ID.5",
		XtreamProviderID: "XC1",
		Name:             "CA | CBC News HD",
	})
	if rFuzzyReview.Matched {
		t.Fatalf("Expected medium-confidence fuzzy to queue for review rather than auto-apply: %+v", rFuzzyReview)
	}
	if rFuzzyReview.Suggestion == nil || rFuzzyReview.Suggestion.CandidateXMLTVID != "cbc.ca" {
		t.Fatalf("Expected review suggestion for cbc.ca, got: %+v", rFuzzyReview.Suggestion)
	}

	// Tier 5: Manual override MUST NEVER be overwritten
	rManual := idx.MatchChannel(XEPGChannelStruct{
		XtreamProviderID:   "XC1",
		XtreamEPGChannelID: "tva.ca",
		XmltvFile:          "XEXT.xml",
		XMapping:           "cbc.ca",
		XMappingSource:     "manual",
		XMappingLocked:     true,
	})
	if rManual.Source != "manual" || rManual.XMLTVFile != "XEXT.xml" || rManual.XMLTVID != "cbc.ca" {
		t.Fatalf("Manual lock was overwritten: %+v", rManual)
	}

	// Custom EPG source priority: put XEXT.xml BEFORE provider-own
	Settings.EpgSourcePriority = []string{"XEXT.xml", "provider-own"}
	order := idx.ResolveEPGSourceOrder(XEPGChannelStruct{XtreamProviderID: "XC1"})
	if len(order) < 2 || order[0] != "XEXT.xml" || order[1] != "XXC1.xml" {
		t.Fatalf("Custom priority order failed: %v", order)
	}
}
