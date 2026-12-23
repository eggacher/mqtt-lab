// Package mqtt 实现 MQTT 3.1.1 的报文编解码，不依赖任何第三方库。
//
// 这个包刻意保持"一层报文一层文件"：
//   - packet.go 放固定头、剩余长度（VarInt）、报文类型与公共读写逻辑；
//   - 每种报文一个文件（connect.go、publish.go ...），文件开头注明规范章节；
//   - validate.go 放 UTF-8 字符串、主题名、主题过滤器这些字段级校验；
//   - describe.go 把报文打印成学习用的字段摘要（broker 的 -debug 用）。
//
// 规范条目号以注释形式标在关键校验旁边，例如 [MQTT-3.1.2-5]。
package mqtt
