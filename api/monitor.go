package api

type ServiceStats struct {
	ProbeMS int64  `json:"probe_ms"`
	Active  int64  `json:"active"`
	Dropped uint64 `json:"dropped"`
	Failed  uint64 `json:"failed"`
}
type MachineSample struct {
	At   int64 `json:"at"`
	CPU  int   `json:"cpu"`
	RAM  int   `json:"ram"`
	Disk int   `json:"disk"`
	Rx   int64 `json:"rx"`
	Tx   int64 `json:"tx"`
	TCP  int64 `json:"tcp"`
}
type EntranceProbe struct {
	ID    string `json:"id"`
	MS    int64  `json:"ms"`
	State string `json:"state"`
}
type RouteReport struct {
	Job       string          `json:"job"`
	At        int64           `json:"at"`
	Available bool            `json:"available"`
	Entrances []EntranceProbe `json:"entrances"`
	Hops      []HopHealth     `json:"hops"`
}
