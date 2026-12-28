package api

import (
	"net/http"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/influent"
)

func (s *Server) registerAdapterRoutes(mux *http.ServeMux) {
	for _, name := range s.cfg.InfluentPlugins {
		name := name
		mux.Handle("/influent/"+name+"/", http.StripPrefix("/influent/"+name, s.liveInfluentHandler(name)))
	}
	for _, name := range s.cfg.EffluentPlugins {
		name := name
		mux.Handle("/effluent/"+name+"/", http.StripPrefix("/effluent/"+name, s.liveEffluentHandler(name)))
	}
}

func (s *Server) liveInfluentHandler(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.supervisor == nil {
			writeError(w, http.StatusNotFound, "adapter not found")
			return
		}
		live := s.supervisor.CurrentAdapter(core.DirectionInfluent, name)
		provider, ok := live.(influent.ConfigAPIProvider)
		if !ok || provider == nil {
			writeError(w, http.StatusNotFound, "adapter config routes not found")
			return
		}
		mux := http.NewServeMux()
		provider.RegisterConfigRoutes(mux)
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) liveEffluentHandler(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.supervisor == nil {
			writeError(w, http.StatusNotFound, "adapter not found")
			return
		}
		live := s.supervisor.CurrentAdapter(core.DirectionEffluent, name)
		provider, ok := live.(effluent.ConfigAPIProvider)
		if !ok || provider == nil {
			writeError(w, http.StatusNotFound, "adapter config routes not found")
			return
		}
		mux := http.NewServeMux()
		provider.RegisterConfigRoutes(mux)
		mux.ServeHTTP(w, r)
	})
}
