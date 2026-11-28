//go:build !qqt_effect_test

package probe

// Release builds never contain a callable prank/announcement test action.
func (server *Server) executeLocalEffectTest(_ *connectionSession, _ []string) (string, func()) {
	return "当前服务端未编译本机效果测试入口。", nil
}
