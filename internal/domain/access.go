package domain

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"slices"
)

type AccessPolicy struct {
	RPM        int     `json:"rpm"`
	TPM        int     `json:"tpm"`
	Restricted bool    `json:"restricted"`
	BindingIDs []int64 `json:"binding_ids"`
}

func (p AccessPolicy) Allows(id int64) bool {
	return !p.Restricted || slices.Contains(p.BindingIDs, id)
}
func (p AccessPolicy) Value() (driver.Value, error) { b, err := json.Marshal(p); return string(b), err }
func (p *AccessPolicy) Scan(v any) error {
	if v == nil {
		*p = AccessPolicy{}
		return nil
	}
	b, ok := v.([]byte)
	if !ok {
		return fmt.Errorf("invalid policy")
	}
	return json.Unmarshal(b, p)
}
