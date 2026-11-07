// Package fire forms wildfires from VIIRS detections following the Definisi Kebakaran
// of the M2 specification. It is pure and deterministic: the same inputs in the same
// order always give the same fires and the same identifiers.
package fire

// Status says how a detection takes part in fire forming.
type Status string

// Detection statuses.
const (
	// Included detections are connected into groups.
	Included Status = "included"
	// Excluded detections have confidence l and wait for a possible update.
	Excluded Status = "excluded"
	// Retracted detections were withdrawn by the feed.
	Retracted Status = "retracted"
	// Late detections arrived behind the watermark; they are kept and counted.
	Late Status = "late"
)

// Confidence values of the feed, ordered l < n < h.
const (
	ConfidenceLow     = "l"
	ConfidenceNominal = "n"
	ConfidenceHigh    = "h"
)

// Detection is one hotspot. Key is satellite|acq_date|acq_time|latitude|longitude
// built from the feed's JSON tokens without reformatting.
type Detection struct {
	Key           string
	Satellite     string
	Minute        int64
	Latitude      float64
	Longitude     float64
	Confidence    string
	FRPHundredths int64
	Status        Status
	Group         int64
}

// Change is the part of an update event the processor uses. Nil means unchanged.
type Change struct {
	Confidence    *string
	FRPHundredths *int64
}

func confidenceRank(c string) int {
	switch c {
	case ConfidenceHigh:
		return 2
	case ConfidenceNominal:
		return 1
	}
	return 0
}

// statusFor decides inclusion from confidence alone; lateness is decided elsewhere.
func statusFor(confidence string) Status {
	if confidence == ConfidenceLow {
		return Excluded
	}
	return Included
}
