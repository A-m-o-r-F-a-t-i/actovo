//go:build !windows

package bridge

/**
 * MaybeRunTaskAdmin 在非 Windows 平台上不接管任何命令行参数。
 * 参数 args：命令行参数切片。
 * 返回值：始终返回 0, false。
 */
func MaybeRunTaskAdmin(args []string) (int, bool) {
	return 0, false
}
