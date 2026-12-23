package store

import (
	"database/sql"
	"fmt"
)

func migrateToSchemaV4(tx *sql.Tx) error {
	// Origin-AS filtering: "accept only what this peer originates" (per
	// peer, since it needs the peer's own ASN) and "accept only origins in
	// this AS set" (per policy, so it can be shared).
	if err := ensureColumn(tx, "peers", "origin_peer_only", `ALTER TABLE peers ADD COLUMN origin_peer_only INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	return ensureColumn(tx, "policies", "origin_as_set_id", `ALTER TABLE policies ADD COLUMN origin_as_set_id INTEGER REFERENCES as_sets(id)`)
}

func migrateToSchemaV5(tx *sql.Tx) error {
	// RPKI origin validation: off, log-only, or reject invalids.
	return ensureColumn(tx, "policies", "rov", `ALTER TABLE policies ADD COLUMN rov TEXT NOT NULL DEFAULT 'off'`)
}

func migrateToSchemaV12(tx *sql.Tx) error {
	// A policy can match a single community: import rejects a route carrying
	// it, export accepts one: the customer-signalling pattern.
	return ensureColumn(tx, "policies", "match_community", `ALTER TABLE policies ADD COLUMN match_community TEXT NOT NULL DEFAULT ''`)
}

func migrateToSchemaV15(tx *sql.Tx) error {
	// BFD per peer, and RFC 7999 blackhole acceptance per import policy.
	if err := ensureColumn(tx, "peers", "bfd", `ALTER TABLE peers ADD COLUMN bfd INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	return ensureColumn(tx, "policies", "accept_blackhole", `ALTER TABLE policies ADD COLUMN accept_blackhole INTEGER NOT NULL DEFAULT 0`)
}

func migrateToSchemaV44(tx *sql.Tx) error {
	// Both families by default: that is what every policy rendered before the column
	// existed, so an older database keeps its config after the upgrade.
	return ensureColumn(tx, "policies", "families", `ALTER TABLE policies ADD COLUMN families TEXT NOT NULL DEFAULT 'both'`)
}

// migrateToSchemaV45 removes the policy direction: a policy is a reusable rule
// set, and its chain assignment states whether it is used on import or export.
// Rules the old renderer ignored by direction are made explicit, and the
// direction-dependent MatchCommunity action is written into the row, so no
// stored routing policy changes meaning.
func migrateToSchemaV45(tx *sql.Tx) error {
	if err := ensureColumn(tx, "policies", "match_community_action", `ALTER TABLE policies ADD COLUMN match_community_action TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	legacy, err := hasColumn(tx, "policies", "direction")
	if err != nil {
		return err
	}
	if legacy {
		if err := migrateLegacyPolicyRules(tx); err != nil {
			return err
		}
	}
	if err := migratePolicyChainsToDirection(tx); err != nil {
		return err
	}
	if !legacy {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE policies DROP COLUMN direction`); err != nil {
		return fmt.Errorf("drop policies.direction: %w", err)
	}
	return nil
}

// migrateLegacyPolicyRules turns what the old direction decided implicitly into
// explicit rule values. The old export renderer ignored the import columns, so
// their schema defaults (reject default route, reject own ASN, reject bogon
// ASNs) must not turn into rules once every policy renders all its columns.
func migrateLegacyPolicyRules(tx *sql.Tx) error {
	if _, err := tx.Exec(`
		UPDATE policies SET match_community_action = CASE direction WHEN ? THEN ? ELSE ? END
		WHERE match_community <> ''`, DirExport, MatchCommunityAccept, MatchCommunityReject); err != nil {
		return fmt.Errorf("migrate match community action: %w", err)
	}
	if _, err := tx.Exec(`
		UPDATE policies SET default_route = '', min_len_v4 = 0, max_len_v4 = 0, min_len_v6 = 0, max_len_v6 = 0,
			reject_own_asn = 0, max_as_path_len = 0, bogon_asns = ?, accept_only_set_id = NULL,
			origin_as_set_id = NULL, rov = ?, set_local_pref = 0, accept_blackhole = 0
		WHERE direction = ?`, BogonASNsOff, ROVOff, DirExport); err != nil {
		return fmt.Errorf("clear unused export checks: %w", err)
	}
	if _, err := tx.Exec(`
		UPDATE policies SET announce_everything = 0, announce_default = 0, announce_from_upstream = 0,
			announce_from_ix = 0, announce_from_customer = 0
		WHERE direction = ?`, DirImport); err != nil {
		return fmt.Errorf("clear unused import permits: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM policy_prefix_sets WHERE policy_id IN (SELECT id FROM policies WHERE direction = ?)`, DirImport); err != nil {
		return fmt.Errorf("clear unused import prefix sets: %w", err)
	}
	return nil
}

// migratePolicyChainsToDirection rebuilds both chain tables so direction is part
// of the key: one policy may now sit in both chains of the same peer or template.
// The assignment rows take their direction from the policy's old column before
// that column is dropped.
func migratePolicyChainsToDirection(tx *sql.Tx) error {
	for _, c := range []struct{ table, key, parent string }{
		{"peer_policies", "peer_id", "peers"},
		{"template_policies", "template_id", "peer_templates"},
	} {
		has, err := hasColumn(tx, c.table, "direction")
		if err != nil {
			return err
		}
		if has {
			continue
		}
		tmp := c.table + "_v45"
		ddl := fmt.Sprintf(`CREATE TABLE %s (
			%s INTEGER NOT NULL REFERENCES %s(id) ON DELETE CASCADE,
			policy_id INTEGER NOT NULL REFERENCES policies(id) ON DELETE RESTRICT,
			direction TEXT NOT NULL,
			position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (%s, policy_id, direction))`, tmp, c.key, c.parent, c.key)
		if _, err := tx.Exec(ddl); err != nil {
			return fmt.Errorf("create %s: %w", tmp, err)
		}
		copyRows := fmt.Sprintf(`INSERT INTO %s (%s, policy_id, direction, position)
			SELECT c.%s, c.policy_id, p.direction, c.position
			FROM %s c JOIN policies p ON p.id = c.policy_id`, tmp, c.key, c.key, c.table)
		if _, err := tx.Exec(copyRows); err != nil {
			return fmt.Errorf("copy %s: %w", c.table, err)
		}
		if _, err := tx.Exec(`DROP TABLE ` + c.table); err != nil {
			return fmt.Errorf("drop old %s: %w", c.table, err)
		}
		if _, err := tx.Exec(`ALTER TABLE ` + tmp + ` RENAME TO ` + c.table); err != nil {
			return fmt.Errorf("rename %s: %w", c.table, err)
		}
	}
	return nil
}
