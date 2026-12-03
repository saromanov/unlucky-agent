package adapter

import "fmt"

const Protocol = 1

type request struct {
	Op         string   `json:"op"`
	Work       string   `json:"work,omitempty"`
	Home       string   `json:"home,omitempty"`
	Scratch    string   `json:"scratch,omitempty"`
	Checkpoint string   `json:"checkpoint,omitempty"`
	Preserve   []string `json:"preserve,omitempty"`
}

type response struct {
	OK           bool              `json:"ok"`
	Protocol     int               `json:"protocol,omitempty"`
	ID           string            `json:"id,omitempty"`
	Tier         string            `json:"tier,omitempty"`
	Version      string            `json:"version,omitempty"`
	Capabilities []string          `json:"capabilities,omitempty"`
	Data         map[string]string `json:"data,omitempty"`
	Error        string            `json:"error,omitempty"`
}

type Info struct {
	Protocol     int
	ID           string
	Tier         string
	Version      string
	Capabilities []string
}

func (r response) err(op string) error {
	if r.Error == "" {
		return fmt.Errorf("adapter %s failed", op)
	}

	return fmt.Errorf("adapter %s: %s", op, r.Error)
}
