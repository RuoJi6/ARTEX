//go:build !with_utls

package clash

// 本文件在未带 with_utls 构建标签时生效，并让编译失败。
//
// sing-box 把 uTLS 做成编译期可选特性：缺少该标签时，vless 的 reality 与
// 所有带 client-fingerprint 的节点会在运行时才报
// "uTLS is not included in this build"。那意味着订阅同步"看起来成功"，
// 但节点全部不可用——故障点离原因很远，很难排查。
//
// 用常量数组下标越界制造编译期错误（而非 init panic，那拦不住构建）：
//
//	go build -tags "embedui with_utls" ./...
const _ = uint(0) - uint(1) // 编译期错误：常量溢出

var _ = [1]struct{}{}[int(uint(0)-uint(1))] // 编译期错误：数组下标为负
