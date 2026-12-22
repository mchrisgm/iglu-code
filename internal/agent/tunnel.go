package agent

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// tunnel is POST /tunnel?port= (spec §24.7): one TCP connection from the
// owner's own computer to a port on this igloo's loopback. Iglu has checked
// who asks and hosting.ports; the ports no site may use stay closed here too.
func (s *Server) tunnel(w http.ResponseWriter, r *http.Request) {
	port, err := strconv.Atoi(r.URL.Query().Get("port"))
	if err != nil || !agentapi.Hostable(port) || s.Sites == nil {
		http.Error(w, "that port cannot be used", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	conn, err := s.Sites.Dial(ctx, port)
	if err != nil {
		slog.Info("a tunnel found nothing listening", "port", port, "error", err.Error())
		http.Error(w, "nothing listens on that port", http.StatusNotFound)
		return
	}
	agentapi.ServeStream(w, r, conn)
}
