package app

// Per-app approvals exist only in the test binary. No global test routes.
type TestAlphaApproval = alphaApproval

func (a *App) SetTestAlphaRoute(host, channel string, approval TestAlphaApproval) {
	gate := a.TransferKeeper.GetICS4Wrapper().(*alphaGate)
	gate.routes[alphaPath{host, channel}] = approval
}
