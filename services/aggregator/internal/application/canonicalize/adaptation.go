package canonicalize

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Adaptation is a schema change the team reviewed and accepted, declared in
// SCHEMA_ADAPTATIONS. Unreviewed changes stay parked; this is how the system is
// "adjusted" before parked messages are reprocessed.
type Adaptation struct {
	Endpoint string
	Kind     string
	From     string
	To       string
}

const (
	// AdaptRename treats field From as field To.
	AdaptRename = "rename"
	// AdaptLevelNumber reads a numeric alert level 1 to 4 in field From as its name.
	AdaptLevelNumber = "level_number"
)

var levelNames = map[string]string{"1": "Normal", "2": "Waspada", "3": "Siaga", "4": "Awas"}

// Adaptations are applied to every record of their endpoint before decoding.
type Adaptations []Adaptation

// ParseAdaptations reads "rename:pvmbg.volcanic-reports:level:alert_level;level_number:pvmbg.volcanic-reports:alert_level".
func ParseAdaptations(text string) (Adaptations, error) {
	var adaptations Adaptations
	for _, rule := range strings.Split(text, ";") {
		if rule = strings.TrimSpace(rule); rule == "" {
			continue
		}
		adaptation, err := parseAdaptation(rule)
		if err != nil {
			return nil, err
		}
		adaptations = append(adaptations, adaptation)
	}
	return adaptations, nil
}

func parseAdaptation(rule string) (Adaptation, error) {
	parts := strings.Split(rule, ":")
	_, known := recordDecoders[endpointOf(parts)]
	switch {
	case len(parts) == 4 && parts[0] == AdaptRename && known:
		return Adaptation{Kind: AdaptRename, Endpoint: parts[1], From: parts[2], To: parts[3]}, nil
	case len(parts) == 3 && parts[0] == AdaptLevelNumber && known:
		return Adaptation{Kind: AdaptLevelNumber, Endpoint: parts[1], From: parts[2]}, nil
	}
	return Adaptation{}, fmt.Errorf("invalid schema adaptation %q", rule)
}

func endpointOf(parts []string) string {
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// apply rewrites one record in place.
func (a Adaptations) apply(endpoint string, fields map[string]json.RawMessage) {
	for _, adaptation := range a {
		if adaptation.Endpoint != endpoint {
			continue
		}
		value, present := fields[adaptation.From]
		if !present {
			continue
		}
		switch adaptation.Kind {
		case AdaptRename:
			if _, taken := fields[adaptation.To]; !taken {
				fields[adaptation.To] = value
				delete(fields, adaptation.From)
			}
		case AdaptLevelNumber:
			if name, ok := levelNames[string(value)]; ok {
				fields[adaptation.From], _ = json.Marshal(name)
			}
		}
	}
}
