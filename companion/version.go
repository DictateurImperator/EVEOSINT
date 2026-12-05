package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
)

const companionVersion = "020"
const companionVersionHeader = "X-EVEOSINT-Companion-Version"
const companionDownloadPage = "https://www.eveosint.com/public/downloads"

type companionUpdateError struct{ Latest string }

func (e *companionUpdateError) Error() string {
	if e.Latest != "" {
		return fmt.Sprintf("Companion update required: download version %s.", e.Latest)
	}
	return "Companion update required. Open Download update."
}
func updateError(response *http.Response) error {
	var p struct {
		Latest string `json:"companion_version"`
	}
	_ = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&p)
	if !regexp.MustCompile(`^[0-9]{3}$`).MatchString(p.Latest) {
		p.Latest = ""
	}
	return &companionUpdateError{Latest: p.Latest}
}
func isUpdateRequired(err error) bool {
	var update *companionUpdateError
	return errors.As(err, &update)
}
