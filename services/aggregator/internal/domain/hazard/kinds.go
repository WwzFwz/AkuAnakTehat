package hazard

const (
	SourceBMKG         = "BMKG"
	SourcePVMBG        = "PVMBG"
	SourceSatelit      = "SATELIT"
	SourceSensorPantai = "SENSOR_PANTAI"

	TypeSeismic  = "SEISMIC"
	TypeVolcanic = "VOLCANIC"
	TypeWildfire = "WILDFIRE"
	TypeCoastal  = "COASTAL"

	SeverityNormal  = "NORMAL"
	SeverityWaspada = "WASPADA"
	SeveritySiaga   = "SIAGA"
	SeverityAwas    = "AWAS"
)

// Sources lists every HazardEvent source in contract order.
var Sources = []string{SourceBMKG, SourcePVMBG, SourceSatelit, SourceSensorPantai}

// Types lists every hazard type in contract order.
var Types = []string{TypeSeismic, TypeVolcanic, TypeWildfire, TypeCoastal}

// Severities lists every severity from lowest to highest.
var Severities = []string{SeverityNormal, SeverityWaspada, SeveritySiaga, SeverityAwas}

var typeOfSource = map[string]string{
	SourceBMKG:         TypeSeismic,
	SourcePVMBG:        TypeVolcanic,
	SourceSatelit:      TypeWildfire,
	SourceSensorPantai: TypeCoastal,
}

// IsSource reports whether value is a known HazardEvent source.
func IsSource(value string) bool {
	_, ok := typeOfSource[value]
	return ok
}

// IsType reports whether value is a known hazard type.
func IsType(value string) bool {
	return contains(Types, value)
}

// IsSeverity reports whether value is a known severity.
func IsSeverity(value string) bool {
	return contains(Severities, value)
}

// TypeOf returns the only hazard type that source may produce.
func TypeOf(source string) string {
	return typeOfSource[source]
}

// SourceOf returns the only source that produces hazardType.
func SourceOf(hazardType string) string {
	for source, kind := range typeOfSource {
		if kind == hazardType {
			return source
		}
	}
	return ""
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
