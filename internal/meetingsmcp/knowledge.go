package meetingsmcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"easyshare/internal/knowledge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type queryIn struct {
	Question string `json:"question"`
}

// 企业知识与听记共用配对通道和当前登录态；检索策略由知识服务推断。
func registerKnowledgeQuery(server *mcp.Server, lookup SessionLookup) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "query_knowledge",
		Description: "检索当前 EasyShare 登录账号可见的企业知识并回答问题，返回答案、文档引用和片段。只需 question，不需要选择检索模式或字段。",
	}, func(ctx context.Context, _ *mcp.ServerSession, params *mcp.CallToolParamsFor[queryIn]) (*mcp.CallToolResult, error) {
		fail := func(message string) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}, nil
		}
		question := strings.TrimSpace(params.Arguments.Question)
		if question == "" {
			return fail("请输入要查找的知识问题")
		}
		session, err := lookup()
		if err != nil || session.Token == "" {
			return fail("请先在 EasyShare 登录知识服务，再重试")
		}
		// 取消与截止时间贯通 HTTP；异常服务不能让工具调用无限占用资源。
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		answer, err := knowledge.NewClient(session.ServerURL).Query(ctx, session.Token, question)
		if err != nil {
			return fail(fmt.Sprintf("知识查询失败，请检查登录态或服务连接后重试：%v", err))
		}
		current, err := lookup()
		if err != nil || current.Token != session.Token || current.ServerURL != session.ServerURL {
			return fail("登录账号或知识服务已变化，请重新查询")
		}
		var text strings.Builder
		text.WriteString(answer.Answer)
		for i, source := range answer.Contexts {
			name := "知识文档"
			if source.Filename != nil && *source.Filename != "" {
				name = *source.Filename
			}
			fmt.Fprintf(&text, "\n\n[%d] %s\n%s", i+1, name, source.Text)
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: text.String()}},
			StructuredContent: answer,
		}, nil
	})
}
