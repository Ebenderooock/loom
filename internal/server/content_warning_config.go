package server

import (
	"context"
	"strings"

	"github.com/ebenderooock/loom/internal/connect"
)

func (s *Server) effectiveWarningKey(ctx context.Context, envKey string) (string, error) {
	if s.connectSvc != nil {
		connections, err := s.connectSvc.ListConnections(ctx)
		if err != nil {
			return "", err
		}
		for _, connection := range connections {
			if connection == nil ||
				connection.Provider != connect.ProviderDoesTheDogDie ||
				!connection.Enabled {
				continue
			}
			if key := strings.TrimSpace(connection.Settings.APIKey); key != "" {
				return key, nil
			}
		}
	}
	return strings.TrimSpace(envKey), nil
}
