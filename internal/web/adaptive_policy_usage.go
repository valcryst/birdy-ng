package web

type policyUserChip struct {
	Label  string
	Href   string
	Staged bool
}

type policyUsersView struct {
	ID, Name, Empty string
	Visible, More   []policyUserChip
}

func policyFunctionUsers(id string, row adaptiveFunctionRow) policyUsersView {
	users := make([]policyUserChip, 0, len(row.Users))
	for _, user := range row.Users {
		users = append(users, policyUserChip{Label: user.Label, Href: user.Href})
	}
	return splitPolicyUsers(id, row.Name, "Not called", 3, users)
}

func policyFilterUsers(id string, row adaptivePolicyRow) policyUsersView {
	users := make([]policyUserChip, 0, len(row.Users))
	for _, user := range row.Users {
		users = append(users, policyUserChip{Label: user.Name, Href: user.Href, Staged: user.Staged})
	}
	return splitPolicyUsers(id, row.Name, "No BGP peers", 3, users)
}

func splitPolicyUsers(id, name, empty string, limit int, users []policyUserChip) policyUsersView {
	limit = min(limit, len(users))
	return policyUsersView{ID: id, Name: name, Empty: empty, Visible: users[:limit], More: users[limit:]}
}

func rpkiPolicyUsers(id string, row adaptiveRPKIPolicyRow) policyUsersView {
	users := make([]policyUserChip, 0, len(row.Peers))
	for _, peer := range row.Peers {
		users = append(users, policyUserChip{Label: peer.Name, Href: "/peers/" + peer.Name + "/edit", Staged: peer.Staged})
	}
	return splitPolicyUsers(id, row.Name, rpkiUnusedText(row.Kind, row.CalledBy), 2, users)
}

func remoteRPKIPolicyUsers(id string, row rpkiPolicyRow) policyUsersView {
	users := make([]policyUserChip, 0, len(row.Peers))
	for _, peer := range row.Peers {
		users = append(users, policyUserChip{Label: peer})
	}
	return splitPolicyUsers(id, row.Name, rpkiUnusedText(row.Kind, row.CalledBy), 2, users)
}

func rpkiUnusedText(kind string, calledBy []string) string {
	switch {
	case kind != rpkiPolicyKindFunction:
		return "no peer imports it"
	case len(calledBy) > 0:
		return "no peer imports a filter that calls it"
	}
	return "no filter calls it"
}
