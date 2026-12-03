//go:build arm && (goarm.7 || arm.7)

package release

// GOARM=7 的构建（发行包的 armv7）。不用 runtime.GOARM：交叉编译到 linux/arm 时这个常量并不存在，
// CI 打包 armv7 时因此失败（Go 1.27 实测）。构建标签随工具链版本改过名字：老版本是 goarm.7，新版本是 arm.7，
// 两个都写上；不认识的标签按不成立算。
func goarm() int { return 7 }
