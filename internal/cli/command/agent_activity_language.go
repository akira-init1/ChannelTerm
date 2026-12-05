package command

import (
	_ "embed"
	"encoding/json"
	"strings"

	"golang.org/x/text/language"
)

// The Electron PO catalogs are canonical. See npm run i18n:export-activity.
//
//go:embed agent_activity_catalog.json
var agentActivityCatalogJSON []byte

type activityCatalog map[string]string

var agentActivityCatalogs = func() map[string]activityCatalog {
	var catalogs map[string]activityCatalog
	if err := json.Unmarshal(agentActivityCatalogJSON, &catalogs); err != nil {
		panic("invalid embedded Agent Activity catalog")
	}
	return catalogs
}()

func agentActivityLanguage(locale string) activityCatalog {
	if locale == "" {
		locale = systemActivityLocale()
	}
	locale, _, _ = strings.Cut(locale, ".")
	locale = strings.ReplaceAll(locale, "_", "-")
	if canonical, err := language.Parse(locale); err == nil {
		if catalog := agentActivityCatalogs[canonical.String()]; catalog != nil {
			return catalog
		}
		base, _ := canonical.Base()
		if base.String() == "zh" {
			script, _ := canonical.Script()
			if script.String() == "Hant" {
				return agentActivityCatalogs["zh-TW"]
			}
			return agentActivityCatalogs["zh-CN"]
		}
		if catalog := agentActivityCatalogs[base.String()]; catalog != nil {
			return catalog
		}
	}
	return agentActivityCatalogs["en"]
}

func (c activityCatalog) tool(name string) string {
	if label := c["tool."+name]; label != "" {
		return label
	}
	return name
}

func (c activityCatalog) label(id string) string {
	if label := c[id]; label != "" {
		return label
	}
	if label := agentActivityCatalogs["en"][id]; label != "" {
		return label
	}
	return strings.TrimPrefix(id, "value.")
}
