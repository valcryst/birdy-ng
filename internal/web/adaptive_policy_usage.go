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
	return splitPolicyUsers(id, row.Name, "Not called", users)
}

func policyFilterUsers(id string, row adaptivePolicyRow) policyUsersView {
	users := make([]policyUserChip, 0, len(row.Users))
	for _, user := range row.Users {
		users = append(users, policyUserChip{Label: user.Name, Href: user.Href, Staged: user.Staged})
	}
	return splitPolicyUsers(id, row.Name, "No BGP peers", users)
}

func splitPolicyUsers(id, name, empty string, users []policyUserChip) policyUsersView {
	limit := min(3, len(users))
	return policyUsersView{ID: id, Name: name, Empty: empty, Visible: users[:limit], More: users[limit:]}
}
