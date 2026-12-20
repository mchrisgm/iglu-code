package status

import "encoding/json"

type incidents struct {
	Active   []Incident `json:"active"`
	Upcoming []Incident `json:"upcoming"`
	Past     []Incident `json:"past"`
}

type statusAlias Status

type jsonStatus struct {
	statusAlias
	Incidents incidents `json:"incidents"`
}

func orEmpty(in []Incident) []Incident {
	if in == nil {
		return []Incident{}
	}
	for i := range in {
		if in[i].Components == nil {
			in[i].Components = []string{}
		}
		if in[i].Updates == nil {
			in[i].Updates = []Update{}
		}
	}
	return in
}

// MarshalJSON writes the shape of /status.json (api/openapi.yaml, StatusPage),
// which the static copy and iglu-admin read back.
func (s Status) MarshalJSON() ([]byte, error) {
	return json.Marshal(jsonStatus{statusAlias(s), incidents{orEmpty(s.Active), orEmpty(s.Upcoming), orEmpty(s.Past)}})
}

// UnmarshalJSON reads what MarshalJSON writes.
func (s *Status) UnmarshalJSON(b []byte) error {
	var j jsonStatus
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*s = Status(j.statusAlias)
	s.Active, s.Upcoming, s.Past = j.Incidents.Active, j.Incidents.Upcoming, j.Incidents.Past
	return nil
}
