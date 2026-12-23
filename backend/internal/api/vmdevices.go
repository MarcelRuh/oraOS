package api

import "net/http"

// GET /vms/devices
func (s *Server) handleVMDevices(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	list, err := s.VMs.Devices()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// PUT /vms/{id}/devices
func (s *Server) handleVMSetDevices(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var req struct {
		Devices []string `json:"devices"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	v, err := s.VMs.SetDevices(r.Context(), actorOf(r), r.PathValue("id"), req.Devices)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
