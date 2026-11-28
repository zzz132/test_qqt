package probe

// privateTestActorIndex exposes only a stable anonymous index in private-file
// order (0..5). Ordinary builds never expose an account mapping through it.
func (server *Server) privateTestActorIndex(uin uint32) (int, bool) {
	if server == nil {
		return 0, false
	}
	return privateTestAdmissionActorIndex(server.privateTestAdmission, uin)
}

func (server *Server) privateTestAccountAllowed(uin uint32) bool {
	if server == nil {
		return privateTestAdmissionAccountAllowed(nil, uin)
	}
	return privateTestAdmissionAccountAllowed(server.privateTestAdmission, uin)
}

func (server *Server) validatePrivateTestAdmission() error {
	if server == nil {
		return validatePrivateTestAdmissionPolicy(nil)
	}
	return validatePrivateTestAdmissionPolicy(server.privateTestAdmission)
}
