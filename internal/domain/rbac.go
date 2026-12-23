package domain

import (
	"os"
	"slices"
	"strings"

	"github.com/jaymart1983/modular-web-app-platform/pkg/auth"
)

// Canonical Fitness RBAC roles.
const (
	RoleAdmin   = "admin"
	RoleTrainer = "trainer"
	RoleClient  = "client"
	RoleSupport = "support"
)

// Capability identifies a discrete authorization capability checked across backend handlers
// and returned to the frontend for navigation and route guards.
type Capability string

const (
	// CapAdminPanel grants access to the Admin section (/admin and /api/fitness/admin/*)
	// for viewing Trainer & Client directories and provisioning/managing accounts.
	CapAdminPanel Capability = "admin.panel"

	// CapTrainerTools grants coaching workspace tools (client roster, programs, schedule,
	// in-person training mode, omnichannel messages, private trainer notes).
	CapTrainerTools Capability = "trainer.tools"

	// CapClientData grants access to client-specific coaching records (profiles, goals,
	// programs, completed workouts, messages). Explicitly denied for the support role.
	CapClientData Capability = "client.data"

	// CapWorkoutLibrary grants read/manage access to the built global workout library.
	CapWorkoutLibrary Capability = "library.workouts"

	// CapEquipmentLibrary grants read/manage access to the global equipment catalog.
	CapEquipmentLibrary Capability = "library.equipment"
)

var roleCapabilities = map[string][]Capability{
	RoleAdmin: {
		CapAdminPanel,
		CapTrainerTools,
		CapClientData,
		CapWorkoutLibrary,
		CapEquipmentLibrary,
	},
	RoleTrainer: {
		CapTrainerTools,
		CapClientData,
		CapWorkoutLibrary,
		CapEquipmentLibrary,
	},
	RoleClient: {
		CapClientData,
	},
	// Support has access to built workouts & equipment catalog ONLY — zero client data.
	RoleSupport: {
		CapWorkoutLibrary,
		CapEquipmentLibrary,
	},
}

func isValidRole(role string) bool {
	_, ok := roleCapabilities[role]
	return ok
}

func hasCapability(p *Profile, cap Capability) bool {
	if p == nil {
		return false
	}
	return slices.Contains(roleCapabilities[p.Role], cap)
}

func capabilitiesForRole(role string) []string {
	caps := roleCapabilities[role]
	out := make([]string, 0, len(caps))
	for _, c := range caps {
		out = append(out, string(c))
	}
	return out
}

func isAdminProfile(p *Profile) bool {
	return hasCapability(p, CapAdminPanel)
}

func isCoachProfile(p *Profile) bool {
	return hasCapability(p, CapTrainerTools)
}

func isSupportProfile(p *Profile) bool {
	return p != nil && p.Role == RoleSupport
}

func canManageWorkoutLibrary(p *Profile) bool {
	return hasCapability(p, CapWorkoutLibrary)
}

func canManageEquipmentLibrary(p *Profile) bool {
	return hasCapability(p, CapEquipmentLibrary)
}

// isBootstrapAdminEmail checks FITNESS_ADMIN_EMAILS and AUTH_ADMIN_EMAILS environment variables
// (comma-separated, case-insensitive) so zero personal emails are ever hardcoded in source code.
func isBootstrapAdminEmail(email string) bool {
	target := strings.ToLower(strings.TrimSpace(email))
	if target == "" {
		return false
	}
	for _, envKey := range []string{"FITNESS_ADMIN_EMAILS", "AUTH_ADMIN_EMAILS"} {
		raw := strings.TrimSpace(os.Getenv(envKey))
		if raw == "" {
			continue
		}
		for _, part := range strings.Split(raw, ",") {
			if strings.ToLower(strings.TrimSpace(part)) == target {
				return true
			}
		}
	}
	return false
}

func isBootstrapAdminUser(u *auth.User) bool {
	if u == nil {
		return false
	}
	return u.Role == "admin" || isBootstrapAdminEmail(u.Email)
}
