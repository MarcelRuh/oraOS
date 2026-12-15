package plans

import (
	"errors"
	"net/http"
)

// Fehlercodes sind stabil: Die API gibt sie unverändert weiter
// (ARCHITECTURE.md §14), die Oberfläche kann darauf reagieren.
const (
	CodeForbidden           = "forbidden"
	CodeInvalidPoolName     = "invalid_pool_name"
	CodeInvalidLayout       = "invalid_layout"
	CodeInvalidDisk         = "invalid_disk"
	CodeNoDisks             = "no_disks"
	CodeDiskUnknown         = "disk_unknown"
	CodeDiskNotAvailable    = "disk_not_available"
	CodeDiskChanged         = "disk_changed"
	CodeDataAppeared        = "data_appeared"
	CodeZFSMissing          = "zfs_missing"
	CodeInventoryIncomplete = "inventory_incomplete"
	CodeScanFailed          = "scan_failed"
	CodePoolNameTaken       = "pool_name_taken"
	CodeMountpointBusy      = "mountpoint_busy"
	CodeConfirmMismatch     = "confirm_mismatch"
	CodePlanNotFound        = "plan_not_found"
	CodePlanNotReady        = "plan_not_ready"
	CodeBusy                = "busy"
	CodeInternal            = "internal"
)

// Error ist ein Fehler mit Code, Meldung für Menschen und HTTP-Status.
// Err ist die interne Ursache (nur Log, nie an den Client).
type Error struct {
	Code    string
	Message string
	Status  int
	Err     error
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Unwrap() error { return e.Err }

func newErr(code string, status int, msg string, cause error) *Error {
	return &Error{Code: code, Message: msg, Status: status, Err: cause}
}

func errForbidden() *Error {
	return newErr(CodeForbidden, http.StatusForbidden, "Dafür braucht es ein Administrator-Konto.", nil)
}

func errNotFound() *Error {
	return newErr(CodePlanNotFound, http.StatusNotFound, "Diesen Plan gibt es nicht (mehr).", nil)
}

func errNotReady(cause error) *Error {
	return newErr(CodePlanNotReady, http.StatusConflict,
		"Der Plan ist abgelaufen, wurde schon ausgeführt oder verworfen. Bitte die Vorschau neu erstellen.", cause)
}

func errBusy() *Error {
	return newErr(CodeBusy, http.StatusConflict,
		"An diesen Platten oder diesem Speicher läuft gerade schon eine Aktion. Bitte warten.", nil)
}

func errInternal(cause error) *Error {
	return newErr(CodeInternal, http.StatusInternalServerError, "Interner Fehler. Details stehen im Systemprotokoll.", cause)
}

// AsError wandelt einen beliebigen Fehler in *Error (unbekannte → internal, nil → nil).
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return errInternal(err)
}
