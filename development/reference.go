package development

// ReferencePolicy names the adapter source and how to interpret a supplied
// replay. It is not an attestation that a fixture was downloaded or verified.
type ReferencePolicy struct {
	Source       string `json:"adapter_source"`
	Region       string `json:"region"`
	Units        string `json:"units"`
	DateField    string `json:"date_field"`
	VersionField string `json:"version_field"`
	Update       string `json:"update"`
}

func referencePolicy(pair string) *ReferencePolicy {
	p := &ReferencePolicy{Update: "explicit_replay_only"}
	switch pair {
	case "calendar/holidays_jp":
		p.Source, p.Region, p.Units = "holidays-jp.github.io", "JP", "calendar_date"
		p.DateField, p.VersionField = "source_time", "source_version"
	case "weather/open_meteo":
		p.Source, p.Region, p.Units = "open-meteo.com", "request_location", "C,mm,cm,weather_code"
		p.DateField, p.VersionField = "source_time", "source_version"
	case "tariff_classification/brazil_portal_unico_classif":
		p.Source, p.Region, p.Units = "portalunico.siscomex.gov.br", "BR", "NCM"
		p.DateField, p.VersionField = "result.official_catalog_effective_date", "result.official_catalog_version"
	case "tariff_classification/china_hs_bianma":
		p.Source, p.Region, p.Units = "hs-bianma.com", "CN", "HS_candidate_unverified"
		p.DateField, p.VersionField = "not_provided", "result.raw_response_sha256"
	case "trade_statistics/comex_stat":
		p.Source, p.Region, p.Units = "api-comexstat.mdic.gov.br", "BR", "metricFOB,metricKG,metricFreight,metricInsurance,metricCIF"
		p.DateField, p.VersionField = "result.queried_at", "result.raw_response_sha256"
	default:
		return nil
	}
	return p
}
