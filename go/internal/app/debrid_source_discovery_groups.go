package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M26.6 group-scoped discovery selector projection.
//
// The Core M18.4 discovery contract only carries group IDs. This projection
// joins those IDs with groups.list so QML can render a selector without any
// free-text IDs: eligibility, ordering, stale rows, counts and group-specific
// warnings are all computed here.

const discoveryMaxGroupIDs = 32

// Group-discovery unavailability reasons surfaced in debrid.source.status.
const (
	discoveryGroupReasonOffline        = "DAEMON_OFFLINE"
	discoveryGroupReasonUnsupported    = "DISCOVERY_UNSUPPORTED"
	discoveryGroupReasonTooOld         = "DAEMON_TOO_OLD"
	discoveryGroupReasonVersionUnknown = "VERSION_UNKNOWN"
)

// discoveryGroupOptionDTO is one row of the joined-group selector.
type discoveryGroupOptionDTO struct {
	GroupID           string `json:"group_id"`
	Name              string `json:"name"`
	Tier              string `json:"tier"`
	TierLabel         string `json:"tier_label"`
	MemberCount       uint32 `json:"member_count"`
	ActivePeerCount   uint32 `json:"active_peer_count"`
	Eligible          bool   `json:"eligible"`
	ReasonCode        string `json:"reason_code,omitempty"`
	DiscoverSelected  bool   `json:"discover_selected"`
	AdvertiseSelected bool   `json:"advertise_selected"`
}

// discoveryStaleGroupDTO is one saved group ID that groups.list does not know.
type discoveryStaleGroupDTO struct {
	GroupID           string `json:"group_id"`
	DiscoverSelected  bool   `json:"discover_selected"`
	AdvertiseSelected bool   `json:"advertise_selected"`
}

// discoveryGroupCountsDTO reports selection counts per list and row counts.
type discoveryGroupCountsDTO struct {
	Discover   int `json:"discover"`
	Advertise  int `json:"advertise"`
	Eligible   int `json:"eligible"`
	Ineligible int `json:"ineligible"`
	Stale      int `json:"stale"`
}

// discoveryGroupOptionsDTO is the debrid.source.discovery.groups response.
type discoveryGroupOptionsDTO struct {
	Supported       bool                      `json:"supported"`
	Editable        bool                      `json:"editable"`
	DaemonConnected bool                      `json:"daemon_connected"`
	MaxGroups       int                       `json:"max_groups"`
	DiscoverIDs     []string                  `json:"discover_ids"`
	AdvertiseIDs    []string                  `json:"advertise_ids"`
	Groups          []discoveryGroupOptionDTO `json:"groups"`
	StaleGroups     []discoveryStaleGroupDTO  `json:"stale_groups"`
	Counts          discoveryGroupCountsDTO   `json:"counts"`
	Warnings        []string                  `json:"warnings"`
}

// normalizeDiscoveryGroupIDs mirrors the core normalization: trim, drop empty
// entries and dedupe preserving order. It never caps (the caller validates the
// limit) and never filters by membership, so stale IDs survive until the user
// removes them.
func normalizeDiscoveryGroupIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// handleDebridSourceDiscoveryGroups projects groups.list plus the live discovery
// config into the rows the QML selector renders. It is an app command, not a new
// core RPC.
func (r *Router) handleDebridSourceDiscoveryGroups(ctx context.Context, reqJSON []byte) []byte {
	// Strict empty/absent request object: unknown fields are rejected.
	if trimmed := bytesTrim(reqJSON); len(trimmed) > 0 {
		var req struct{}
		if err := jsonUnmarshalStrict(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.source.discovery.groups request."))
		}
	}
	m := r.debridSource
	if m == nil || m.client == nil {
		return EncodeErrorCode("source_unavailable", errors.New("Debrid source peer is not available."))
	}
	options, code, err := m.buildDiscoveryGroupOptions(ctx)
	if err != nil {
		return EncodeErrorCode(code, err)
	}
	return EncodeOK(options)
}

// buildDiscoveryGroupOptions loads the live discovery selection, the joined
// groups and builds the selector projection.
func (m *debridSourceManager) buildDiscoveryGroupOptions(ctx context.Context) (discoveryGroupOptionsDTO, string, error) {
	out := discoveryGroupOptionsDTO{
		MaxGroups:    discoveryMaxGroupIDs,
		DiscoverIDs:  []string{},
		AdvertiseIDs: []string{},
		Groups:       []discoveryGroupOptionDTO{},
		StaleGroups:  []discoveryStaleGroupDTO{},
		Warnings:     []string{},
	}
	if m == nil || m.client == nil || !m.client.IsConnected() {
		return out, "source_unavailable", errors.New("peerpolisd is offline.")
	}
	out.DaemonConnected = true
	cfg, _, _ := m.refreshDiscovery(ctx, true)
	if cfg == nil {
		if supported, reason := m.groupDiscoverySupport(); !supported && reason != discoveryGroupReasonOffline {
			return out, "unsupported", discoveryGroupUnsupportedError(reason)
		}
		return out, "source_unreachable", errors.New("Could not load discovery preferences from peerpolisd.")
	}
	if supported, reason := m.groupDiscoverySupport(); !supported {
		return out, "unsupported", discoveryGroupUnsupportedError(reason)
	}
	groups, err := m.client.ListGroups(ctx)
	if err != nil {
		return out, "source_unreachable", errors.New("Could not load your groups from peerpolisd.")
	}
	out.Supported = true
	out.Editable = true
	out.DiscoverIDs = normalizeDiscoveryGroupIDs(cfg.GetDiscoveryGroups())
	out.AdvertiseIDs = normalizeDiscoveryGroupIDs(cfg.GetAdvertiseGroups())
	out.Groups, out.StaleGroups = buildDiscoveryGroupRows(groups, out.DiscoverIDs, out.AdvertiseIDs)
	out.Counts = discoveryGroupCountsDTO{
		Discover:  len(out.DiscoverIDs),
		Advertise: len(out.AdvertiseIDs),
		Stale:     len(out.StaleGroups),
	}
	for _, row := range out.Groups {
		if row.Eligible {
			out.Counts.Eligible++
		} else {
			out.Counts.Ineligible++
		}
	}
	out.Warnings = discoveryGroupWarnings(out)
	return out, "", nil
}

// groupDiscoverySupport reports whether the connected daemon can do Core M18.4
// group-scoped discovery. The version gate exists because an M18.3 daemon
// answers the discovery RPC but silently ignores the group fields.
func (m *debridSourceManager) groupDiscoverySupport() (bool, string) {
	if m == nil || m.client == nil || !m.client.IsConnected() {
		return false, discoveryGroupReasonOffline
	}
	caps := m.client.Capabilities()
	if !caps.Supports(daemon.FeatureDebridSource) {
		return false, discoveryGroupReasonUnsupported
	}
	m.mu.Lock()
	probed, supported := m.discoveryProbed, m.discoverySupported
	m.mu.Unlock()
	if probed && !supported {
		return false, discoveryGroupReasonUnsupported
	}
	ok, known := daemon.GroupDiscoveryVersionSupported(caps.DaemonVersion)
	if !known {
		return false, discoveryGroupReasonVersionUnknown
	}
	if !ok {
		return false, discoveryGroupReasonTooOld
	}
	return true, ""
}

func discoveryGroupUnsupportedError(reason string) error {
	switch reason {
	case discoveryGroupReasonTooOld:
		return errors.New("Group-scoped discovery needs peerpolisd 0.23.0 or newer (Core M18.4). This daemon supports global discovery only.")
	case discoveryGroupReasonVersionUnknown:
		return errors.New("Could not confirm this peerpolisd version. Group-scoped discovery is disabled because older daemons would ignore the group lists.")
	case discoveryGroupReasonUnsupported:
		return errors.New("This peerpolisd version does not support signed discovery.")
	default:
		return errors.New("Group-scoped discovery is unavailable on this peerpolisd.")
	}
}

// buildDiscoveryGroupRows joins joined groups with the saved selection and adds
// stale rows for saved IDs that are not in the group list. Ordering is stable:
// eligible rows (DYADIC then PRIVATE, name, ID), then ineligible known rows
// (SELF, PUBLIC, unknown tier), then stale IDs ascending.
func buildDiscoveryGroupRows(groups []*pbv1.GroupSummary, discoverIDs, advertiseIDs []string) ([]discoveryGroupOptionDTO, []discoveryStaleGroupDTO) {
	discoverSet := discoveryIDSet(discoverIDs)
	advertiseSet := discoveryIDSet(advertiseIDs)
	known := make(map[string]struct{}, len(groups))
	eligible := make([]discoveryGroupOptionDTO, 0, len(groups))
	ineligible := make([]discoveryGroupOptionDTO, 0, len(groups))
	for _, g := range groups {
		if g == nil {
			continue
		}
		summary := toGroupSummaryDTO(g, nil)
		if summary.GroupID == "" {
			continue
		}
		known[summary.GroupID] = struct{}{}
		row := discoveryGroupOptionDTO{
			GroupID:           summary.GroupID,
			Name:              summary.Name,
			Tier:              summary.Tier,
			TierLabel:         summary.TierLabel,
			MemberCount:       summary.MemberCount,
			ActivePeerCount:   summary.ActivePeerCount,
			DiscoverSelected:  discoveryContains(discoverSet, summary.GroupID),
			AdvertiseSelected: discoveryContains(advertiseSet, summary.GroupID),
		}
		switch summary.Tier {
		case "GROUP_TIER_DYADIC", "GROUP_TIER_PRIVATE":
			row.Eligible = true
			eligible = append(eligible, row)
		case "GROUP_TIER_SELF":
			row.ReasonCode = "SELF_TIER"
			ineligible = append(ineligible, row)
		case "GROUP_TIER_PUBLIC":
			row.ReasonCode = "PUBLIC_TIER"
			ineligible = append(ineligible, row)
		default:
			row.ReasonCode = "UNKNOWN_TIER"
			ineligible = append(ineligible, row)
		}
	}
	sortDiscoveryGroupRows(eligible)
	sortDiscoveryGroupRows(ineligible)
	rows := make([]discoveryGroupOptionDTO, 0, len(eligible)+len(ineligible))
	rows = append(rows, eligible...)
	rows = append(rows, ineligible...)

	staleFlags := make(map[string]*discoveryStaleGroupDTO)
	for _, id := range discoverIDs {
		if _, ok := known[id]; ok {
			continue
		}
		row := staleFlags[id]
		if row == nil {
			row = &discoveryStaleGroupDTO{GroupID: id}
			staleFlags[id] = row
		}
		row.DiscoverSelected = true
	}
	for _, id := range advertiseIDs {
		if _, ok := known[id]; ok {
			continue
		}
		row := staleFlags[id]
		if row == nil {
			row = &discoveryStaleGroupDTO{GroupID: id}
			staleFlags[id] = row
		}
		row.AdvertiseSelected = true
	}
	stale := make([]discoveryStaleGroupDTO, 0, len(staleFlags))
	for _, row := range staleFlags {
		stale = append(stale, *row)
	}
	sort.SliceStable(stale, func(i, j int) bool { return stale[i].GroupID < stale[j].GroupID })
	return rows, stale
}

func discoveryIDSet(ids []string) map[string]struct{} {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

func discoveryContains(set map[string]struct{}, id string) bool {
	_, ok := set[id]
	return ok
}

// discoveryTierRank matches the daemon tier ordering used by groups.list.
func discoveryTierRank(tier string) int {
	switch tier {
	case "GROUP_TIER_SELF":
		return 0
	case "GROUP_TIER_DYADIC":
		return 1
	case "GROUP_TIER_PRIVATE":
		return 2
	case "GROUP_TIER_PUBLIC":
		return 3
	default:
		return 4
	}
}

func sortDiscoveryGroupRows(rows []discoveryGroupOptionDTO) {
	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := discoveryTierRank(rows[i].Tier), discoveryTierRank(rows[j].Tier)
		if ri != rj {
			return ri < rj
		}
		ni, nj := strings.ToLower(rows[i].Name), strings.ToLower(rows[j].Name)
		if ni != nj {
			return ni < nj
		}
		return rows[i].GroupID < rows[j].GroupID
	})
}

// discoveryGroupWarnings builds the group-specific warnings shown above the
// selector. Daemon consent warnings stay in debrid.source.status and are not
// duplicated here.
func discoveryGroupWarnings(options discoveryGroupOptionsDTO) []string {
	warnings := make([]string, 0, 4)
	if n := len(options.StaleGroups); n > 0 {
		if n == 1 {
			warnings = append(warnings, "1 saved group ID is not in your group list.")
		} else {
			warnings = append(warnings, fmt.Sprintf("%d saved group IDs are not in your group list.", n))
		}
	}
	inert := 0
	for _, row := range options.Groups {
		if row.Eligible {
			continue
		}
		if row.DiscoverSelected || row.AdvertiseSelected {
			inert++
		}
	}
	if inert > 0 {
		if inert == 1 {
			warnings = append(warnings, "1 selected group cannot use group-scoped discovery (personal, public or unknown tier). Remove it to stop sending its ID.")
		} else {
			warnings = append(warnings, fmt.Sprintf("%d selected groups cannot use group-scoped discovery (personal, public or unknown tier). Remove them to stop sending their IDs.", inert))
		}
	}
	if over := len(options.DiscoverIDs) - discoveryMaxGroupIDs; over > 0 {
		warnings = append(warnings, fmt.Sprintf("Select at most %d groups per list. Remove %d selection(s) from Discover to save.", discoveryMaxGroupIDs, over))
	}
	if over := len(options.AdvertiseIDs) - discoveryMaxGroupIDs; over > 0 {
		warnings = append(warnings, fmt.Sprintf("Select at most %d groups per list. Remove %d selection(s) from Announce to save.", discoveryMaxGroupIDs, over))
	}
	return warnings
}
