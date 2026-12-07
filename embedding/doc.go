// Package embedding 是对 embedding 模型服务的唯一入口。
//
// 为什么独立成包：表情检索（emote_find）与以后的记忆索引都要把文本变成
// 向量，两处不该各写一套 HTTP 客户端。这里统一协议、超时、重试与批量。
//
// 协议选择 **OpenAI 兼容的 /v1/embeddings**，理由是它已经成了事实标准：
// OpenAI、Ollama（/v1/embeddings）、vLLM、LM Studio、各类自建网关都认。
// 反过来说，绑死某一家（比如只支持 Ollama 的 /api/embeddings）会让
// 换后端等于改代码。
//
// 配置全部由调用方给（见 Config）。没配置时 Client 是 nil，调用方据此
// 关闭依赖它的功能——比注册一个必然失败的工具诚实。
package embedding
