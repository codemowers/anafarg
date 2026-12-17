package v1alpha1

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// AllJobs marks an omitted job in decoded specs: discovery resolves the family
// across jobs. It is not resource syntax; explicit "*" jobs are rejected. An
// explicit empty job still selects recording-rule series without a job label.
const AllJobs = "*"

func validJob(job string) error {
	if job == AllJobs {
		return fmt.Errorf("job %q is not supported; omit job to select every job", job)
	}
	return nil
}

func decodeSourceJob(data []byte, target any) (string, error) {
	// Custom unmarshalling does not inherit the caller's strictness.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return "", err
	}
	var source struct {
		Job *string `json:"job"`
	}
	if err := json.Unmarshal(data, &source); err != nil {
		return "", err
	}
	if source.Job == nil {
		return AllJobs, nil
	}
	return *source.Job, validJob(*source.Job)
}

func encodeSourceJob(value any, job string) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if job == AllJobs {
		delete(fields, "job")
	} else {
		fields["job"], err = json.Marshal(job)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

func (f *FamilyRef) UnmarshalJSON(data []byte) error {
	type source FamilyRef
	job, err := decodeSourceJob(data, (*source)(f))
	if err == nil {
		f.Job = job
	}
	return err
}
func (f FamilyRef) MarshalJSON() ([]byte, error) {
	type source FamilyRef
	return encodeSourceJob(source(f), f.Job)
}
func (s *SeriesRef) UnmarshalJSON(data []byte) error {
	type source SeriesRef
	job, err := decodeSourceJob(data, (*source)(s))
	if err == nil {
		s.Job = job
	}
	return err
}
func (s SeriesRef) MarshalJSON() ([]byte, error) {
	type source SeriesRef
	return encodeSourceJob(source(s), s.Job)
}
