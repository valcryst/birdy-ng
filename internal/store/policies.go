package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// Channel directions. A peer channel assigns policies as its import chain or
// its export chain; the direction belongs to the assignment, never to the
// reusable policy. Imports and exports compose differently: an import chain
// rejects a route no policy lets pass, an export chain announces a route one
// policy accepts.
const (
	DirImport = "import"
	DirExport = "export"
)

// How a policy treats the default route. Empty leaves the route to the other
// policies in the chain.
const (
	DefaultReject = "reject" // 0.0.0.0/0 and ::/0 are dropped
	DefaultAccept = "accept" // the default is accepted alongside everything else
	DefaultOnly   = "only"   // nothing but the default is accepted
)

// How a policy treats reserved AS numbers in the received path.
const (
	BogonASNsOff           = "off"
	BogonASNsAll           = "all"
	BogonASNsExceptPrivate = "except_private" // for peers that legitimately use a private ASN
)

// Explicit actions of a MatchCommunity rule. An object stores the action, so
// the same match means the same thing in an import and in an export chain.
const (
	MatchCommunityReject = "reject"
	MatchCommunityAccept = "accept"
)

// FamiliesBoth is the render scope of a policy that serves IPv4 and IPv6. The
// single-family values are FamilyV4 and FamilyV6.
const FamiliesBoth = "both"

// PolicyFamiliesProblem is the refusal an empty render scope gets from the form.
// Validate reads the empty value as FamiliesBoth, because that is what a policy
// without a choice renders; only the form can tell "both" from "unanswered".
const PolicyFamiliesProblem = "Choose IPv4, IPv6 or both."

var (
	defaultRouteModes   = map[string]bool{"": true, DefaultReject: true, DefaultAccept: true, DefaultOnly: true}
	bogonASNModes       = map[string]bool{BogonASNsOff: true, BogonASNsAll: true, BogonASNsExceptPrivate: true}
	matchCommunityModes = map[string]bool{MatchCommunityReject: true, MatchCommunityAccept: true}
)

// Policy is one reusable rule set with no import or export direction of its
// own. Peers and templates assign it to a channel's import or export chain;
// the same object may appear in both at once.
type Policy struct {
	ID          int64
	Name        string
	Description string
	Builtin     bool

	// Checks and actions. Each configured rule is an explicit statement; an
	// empty value means the policy carries no rule of that kind.
	DefaultRoute    string
	MinLenV4        int
	MaxLenV4        int
	MinLenV6        int
	MaxLenV6        int
	RejectOwnASN    bool
	MaxASPathLen    int
	BogonASNs       string
	AcceptOnlySetID sql.NullInt64
	// OriginASSetID accepts only prefixes whose origin AS is a member of this
	// AS set; this is how an IRR AS-SET, once expanded, is actually enforced.
	OriginASSetID sql.NullInt64
	// ROV is RPKI route-origin validation: off, log, or reject.
	ROV          string
	SetLocalPref int64

	// Permit rules. They accept a route that matches; a chain may combine them
	// with other policies, so an object holding none permits nothing.
	AnnounceEverything   bool
	AnnounceDefault      bool
	AnnounceFromUpstream bool
	AnnounceFromIX       bool
	AnnounceFromCustomer bool
	SetIDs               []int64 // prefix sets this policy accepts

	// Families is the render scope: both, FamilyV4 or FamilyV6. A policy renders
	// one function per family it names, and a peer's filter skips it on the other
	// channel. Empty means both, which is what a policy without a choice renders.
	Families string

	RejectBogonPrefixes bool
	// MatchCommunity matches a single BGP community on the route and
	// MatchCommunityAction states what happens to a matching route: reject or
	// accept. Empty MatchCommunity = no community match.
	MatchCommunity       string
	MatchCommunityAction string
	// AcceptBlackhole makes an import chain honour the RFC 7999 BLACKHOLE
	// community (65535:666): a host route (a /32 or /128) tagged with it becomes
	// a discard once it has passed every policy in the chain, exempt only from
	// the prefix-length bounds and RPKI, and inside every allow-list in it. A
	// chain with no allow-list honours none: nothing else says which addresses
	// the peer holds.
	AcceptBlackhole bool
}

// HasChecks reports whether any reject or action rule is configured.
func (p Policy) HasChecks() bool {
	return p.DefaultRoute != "" || p.RejectBogonPrefixes ||
		p.MinLenV4 != 0 || p.MaxLenV4 != 0 || p.MinLenV6 != 0 || p.MaxLenV6 != 0 ||
		p.RejectOwnASN || p.MaxASPathLen > 0 || p.SetLocalPref > 0 || p.AcceptBlackhole ||
		(p.BogonASNs != "" && p.BogonASNs != BogonASNsOff) ||
		(p.ROV != "" && p.ROV != ROVOff) ||
		p.AcceptOnlySetID.Valid || p.OriginASSetID.Valid ||
		(p.MatchCommunity != "" && p.MatchCommunityAction == MatchCommunityReject)
}

// HasPermitCondition reports whether a permit rule other than the announce sets
// can accept a route.
func (p Policy) HasPermitCondition() bool {
	return p.AnnounceEverything || p.AnnounceDefault ||
		p.DefaultRoute == DefaultAccept || p.DefaultRoute == DefaultOnly ||
		p.AnnounceFromUpstream || p.AnnounceFromIX || p.AnnounceFromCustomer ||
		(p.MatchCommunity != "" && p.MatchCommunityAction == MatchCommunityAccept)
}

// HasPermits reports whether the policy carries any permit rule.
func (p Policy) HasPermits() bool { return p.HasPermitCondition() || len(p.SetIDs) > 0 }

// HasRules reports whether the policy carries any rule or action at all.
func (p Policy) HasRules() bool { return p.HasChecks() || p.HasPermits() }

func (p *Policy) Validate() map[string]string {
	var errs map[string]string
	p.Name, errs = validateIdentDesc(p.Name, p.Description, MaxPolicyNameLen)

	if p.Families == "" {
		p.Families = FamiliesBoth
	}
	if p.Families != FamiliesBoth && p.Families != FamilyV4 && p.Families != FamilyV6 {
		errs["families"] = PolicyFamiliesProblem
	}

	p.DefaultRoute = strings.TrimSpace(p.DefaultRoute)
	if !defaultRouteModes[p.DefaultRoute] {
		errs["defaultRoute"] = "Choose no rule, reject, accept or accept-only."
	}
	if p.BogonASNs == "" {
		p.BogonASNs = BogonASNsOff
	}
	if !bogonASNModes[p.BogonASNs] {
		errs["bogonAsns"] = "Choose off, all, or all except private."
	}
	if p.ROV == "" {
		p.ROV = ROVOff
	}
	if !rovModes[p.ROV] {
		errs["rov"] = "Choose off, log only, or reject invalid."
	}
	if msg := checkLenBounds(p.MinLenV4, p.MaxLenV4, 32); msg != "" {
		errs["lenV4"] = msg
	}
	if msg := checkLenBounds(p.MinLenV6, p.MaxLenV6, 128); msg != "" {
		errs["lenV6"] = msg
	}
	// A window in a family the policy does not render would be dropped without a
	// word, which reads as a check that is in force.
	if p.Families == FamilyV4 && (p.MinLenV6 != 0 || p.MaxLenV6 != 0) {
		errs["lenV6"] = "IPv6 is switched off for this policy."
	}
	if p.Families == FamilyV6 && (p.MinLenV4 != 0 || p.MaxLenV4 != 0) {
		errs["lenV4"] = "IPv4 is switched off for this policy."
	}
	if p.MaxASPathLen < 0 || p.MaxASPathLen > 255 {
		errs["maxAsPathLen"] = "Enter a length between 1 and 255, or 0 to not check."
	}
	if p.SetLocalPref < 0 || p.SetLocalPref > 4294967295 {
		errs["setLocalPref"] = "Enter a local preference, or 0 to leave it alone."
	}

	p.MatchCommunity = strings.TrimSpace(p.MatchCommunity)
	p.MatchCommunityAction = strings.TrimSpace(p.MatchCommunityAction)
	if _, _, msg := ParseMatchCommunityRef(p.MatchCommunity); msg != "" {
		errs["matchCommunity"] = msg
	}
	if p.MatchCommunity == "" {
		p.MatchCommunityAction = ""
	} else if !matchCommunityModes[p.MatchCommunityAction] {
		errs["matchCommunityAction"] = "Choose whether a matched route is rejected or accepted."
	}

	return errs
}

// checkLenBounds validates a prefix-length window. 0/0 means "no bound".
func checkLenBounds(minLen, maxLen, bits int) string {
	if minLen == 0 && maxLen == 0 {
		return ""
	}
	switch {
	case minLen < 0 || maxLen < 0 || minLen > bits || maxLen > bits:
		return fmt.Sprintf("Prefix lengths must be between 0 and %d.", bits)
	case maxLen != 0 && minLen > maxLen:
		return "The shortest prefix length must not exceed the longest."
	}
	return ""
}

const policyCols = `id, name, description, builtin,
	default_route, min_len_v4, max_len_v4, min_len_v6, max_len_v6,
	reject_own_asn, max_as_path_len, bogon_asns, accept_only_set_id, origin_as_set_id, rov, set_local_pref,
	announce_everything, announce_default, announce_from_upstream, announce_from_ix,
	announce_from_customer, reject_bogon_prefixes, match_community, match_community_action, accept_blackhole, families`

func scanPolicy(sc scanner, extra ...any) (Policy, error) {
	var p Policy
	args := []any{&p.ID, &p.Name, &p.Description, &p.Builtin,
		&p.DefaultRoute, &p.MinLenV4, &p.MaxLenV4, &p.MinLenV6, &p.MaxLenV6,
		&p.RejectOwnASN, &p.MaxASPathLen, &p.BogonASNs, &p.AcceptOnlySetID, &p.OriginASSetID, &p.ROV, &p.SetLocalPref,
		&p.AnnounceEverything, &p.AnnounceDefault, &p.AnnounceFromUpstream, &p.AnnounceFromIX,
		&p.AnnounceFromCustomer, &p.RejectBogonPrefixes, &p.MatchCommunity, &p.MatchCommunityAction, &p.AcceptBlackhole, &p.Families}
	args = append(args, extra...)
	err := sc.Scan(args...)
	if p.Families == "" {
		p.Families = FamiliesBoth
	}
	return p, err
}

func (s *Store) ListPolicies() ([]Policy, error) {
	rows, err := s.db.Query(`SELECT ` + policyCols + ` FROM policies ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("store: list policies: %w", err)
	}
	defer rows.Close()
	var out []Policy
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		ids, err := s.policySetIDs(s.db, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].SetIDs = ids
	}
	return out, nil
}

func (s *Store) GetPolicyByName(name string) (Policy, error) {
	row := s.db.QueryRow(`SELECT `+policyCols+` FROM policies WHERE name = ?`, name)
	p, err := scanPolicy(row)
	if err == sql.ErrNoRows {
		return Policy{}, ErrNotFound
	}
	if err != nil {
		return Policy{}, fmt.Errorf("store: get policy: %w", err)
	}
	if p.SetIDs, err = s.policySetIDs(s.db, p.ID); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// policySetIDs reads through q, so a chain read inside a transaction stays in it.
func (s *Store) policySetIDs(q querier, policyID int64) ([]int64, error) {
	rows, err := q.Query(`SELECT set_id FROM policy_prefix_sets WHERE policy_id = ? ORDER BY position, set_id`, policyID)
	if err != nil {
		return nil, fmt.Errorf("store: policy prefix sets: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) CreatePolicy(p Policy) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ts := now()
	res, err := tx.Exec(`
		INSERT INTO policies (name, description, builtin,
			default_route, min_len_v4, max_len_v4, min_len_v6, max_len_v6,
			reject_own_asn, max_as_path_len, bogon_asns, accept_only_set_id, origin_as_set_id, rov, set_local_pref,
			announce_everything, announce_default, announce_from_upstream, announce_from_ix,
			announce_from_customer, reject_bogon_prefixes, match_community, match_community_action, accept_blackhole, families, created_at, updated_at)
		VALUES (?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Description,
		p.DefaultRoute, p.MinLenV4, p.MaxLenV4, p.MinLenV6, p.MaxLenV6,
		p.RejectOwnASN, p.MaxASPathLen, p.BogonASNs, p.AcceptOnlySetID, p.OriginASSetID, p.ROV, p.SetLocalPref,
		p.AnnounceEverything, p.AnnounceDefault, p.AnnounceFromUpstream, p.AnnounceFromIX,
		p.AnnounceFromCustomer, p.RejectBogonPrefixes, p.MatchCommunity, p.MatchCommunityAction, p.AcceptBlackhole, p.Families, ts, ts)
	if err != nil {
		return 0, fmt.Errorf("store: create policy: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := replacePolicySets(tx, id, p.SetIDs); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (s *Store) UpdatePolicy(p Policy) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
		UPDATE policies SET name = ?, description = ?,
			default_route = ?, min_len_v4 = ?, max_len_v4 = ?, min_len_v6 = ?, max_len_v6 = ?,
			reject_own_asn = ?, max_as_path_len = ?, bogon_asns = ?, accept_only_set_id = ?,
			origin_as_set_id = ?, rov = ?, set_local_pref = ?,
			announce_everything = ?, announce_default = ?, announce_from_upstream = ?, announce_from_ix = ?,
			announce_from_customer = ?, reject_bogon_prefixes = ?, match_community = ?, match_community_action = ?, accept_blackhole = ?,
			families = ?, updated_at = ?
		WHERE id = ?`,
		p.Name, p.Description,
		p.DefaultRoute, p.MinLenV4, p.MaxLenV4, p.MinLenV6, p.MaxLenV6,
		p.RejectOwnASN, p.MaxASPathLen, p.BogonASNs, p.AcceptOnlySetID, p.OriginASSetID, p.ROV, p.SetLocalPref,
		p.AnnounceEverything, p.AnnounceDefault, p.AnnounceFromUpstream, p.AnnounceFromIX,
		p.AnnounceFromCustomer, p.RejectBogonPrefixes, p.MatchCommunity, p.MatchCommunityAction, p.AcceptBlackhole, p.Families, now(), p.ID)
	if err != nil {
		return fmt.Errorf("store: update policy: %w", err)
	}
	if err := affectedOne(res); err != nil {
		return err
	}
	if err := replacePolicySets(tx, p.ID, p.SetIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func replacePolicySets(tx *sql.Tx, policyID int64, setIDs []int64) error {
	if _, err := tx.Exec(`DELETE FROM policy_prefix_sets WHERE policy_id = ?`, policyID); err != nil {
		return err
	}
	for i, id := range setIDs {
		if _, err := tx.Exec(`INSERT INTO policy_prefix_sets (policy_id, set_id, position) VALUES (?, ?, ?)`, policyID, id, i); err != nil {
			return fmt.Errorf("store: attach prefix set to policy: %w", err)
		}
	}
	return nil
}

// DeletePolicy refuses while any peer or peer template still names it:
// silently detaching would change what those sessions import or announce. A
// linked peer already counts through its own materialised chain rows, so the
// template count is the templates themselves, not the peers behind them.
func (s *Store) DeletePolicy(id int64) error {
	var peers, templates int
	if err := s.db.QueryRow(`SELECT COUNT(DISTINCT peer_id) FROM peer_policies WHERE policy_id = ?`, id).Scan(&peers); err != nil {
		return err
	}
	if err := s.db.QueryRow(`SELECT COUNT(DISTINCT template_id) FROM template_policies WHERE policy_id = ?`, id).Scan(&templates); err != nil {
		return err
	}
	switch {
	case peers > 0 && templates > 0:
		return fmt.Errorf("store: policy is attached to %d peer(s) and %d peer template(s)", peers, templates)
	case peers > 0:
		return fmt.Errorf("store: policy is attached to %d peer(s)", peers)
	case templates > 0:
		return fmt.Errorf("store: policy is attached to %d peer template(s)", templates)
	}
	res, err := s.db.Exec(`DELETE FROM policies WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete policy: %w", err)
	}
	return affectedOne(res)
}

// PeerPolicies returns the peer's chains, each already in application order.
func (s *Store) PeerPolicies(peerID int64) (imports, exports []Policy, err error) {
	return s.chainFor(s.db, "peer_policies", "peer_id", peerID)
}

// querier is the slice of *sql.DB and *sql.Tx the chain readers need, so a
// chain can be read inside the transaction that is about to rewrite it.
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// chainFor reads both ordered chains out of peer_policies or template_policies.
// The assignment row states the direction; a policy has none of its own. The
// table and key are code constants, never user input, which is the only reason
// they are spliced into the SQL.
func (s *Store) chainFor(q querier, table, key string, id int64) (imports, exports []Policy, err error) {
	rows, err := q.Query(`
		SELECT `+withPrefix(policyCols, "p.")+`, c.direction
		FROM `+table+` c JOIN policies p ON p.id = c.policy_id
		WHERE c.`+key+` = ? ORDER BY c.direction, c.position, p.name`, id)
	if err != nil {
		return nil, nil, fmt.Errorf("store: %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var direction string
		p, err := scanPolicy(rows, &direction)
		if err != nil {
			return nil, nil, err
		}
		if direction == DirExport {
			exports = append(exports, p)
		} else {
			imports = append(imports, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	for i := range imports {
		if imports[i].SetIDs, err = s.policySetIDs(q, imports[i].ID); err != nil {
			return nil, nil, err
		}
	}
	for i := range exports {
		if exports[i].SetIDs, err = s.policySetIDs(q, exports[i].ID); err != nil {
			return nil, nil, err
		}
	}
	return imports, exports, nil
}

// withPrefix qualifies a column list for a join.
func withPrefix(cols, prefix string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = prefix + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// SetPeerPolicies replaces both chains, each in its own application order.
func (s *Store) SetPeerPolicies(peerID int64, importIDs, exportIDs []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := replaceChain(tx, "peer_policies", "peer_id", peerID, importIDs, exportIDs); err != nil {
		return err
	}
	return tx.Commit()
}

// replaceChain rewrites both directions of one row's chain in either chain
// table, inside the caller's transaction. Position counts per direction, so the
// same policy can sit at any place in both chains at once. See chainFor for why
// the table name is spliced in.
func replaceChain(tx *sql.Tx, table, key string, id int64, importIDs, exportIDs []int64) error {
	if _, err := tx.Exec(`DELETE FROM `+table+` WHERE `+key+` = ?`, id); err != nil {
		return err
	}
	for _, chain := range []struct {
		direction string
		ids       []int64
	}{{DirImport, importIDs}, {DirExport, exportIDs}} {
		for pos, pid := range chain.ids {
			if _, err := tx.Exec(`INSERT INTO `+table+` (`+key+`, policy_id, direction, position) VALUES (?, ?, ?, ?)`, id, pid, chain.direction, pos); err != nil {
				return fmt.Errorf("store: attach policy (%s): %w", table, err)
			}
		}
	}
	return nil
}

// PrefixSetUsage counts every reference to a prefix set, so a delete can
// explain itself instead of tripping a foreign key.
func (s *Store) PrefixSetUsage(setID int64) (int, error) {
	var n, m int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM policy_prefix_sets WHERE set_id = ?`, setID).Scan(&n); err != nil {
		return 0, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM policies WHERE accept_only_set_id = ?`, setID).Scan(&m); err != nil {
		return 0, err
	}
	return n + m, nil
}
