package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Mark's tools on itself. Only the owner's session has them.
const (
	RestartTool   = "mcp__mark__restart_mark"
	UpdateTool    = "mcp__mark__update_mark"
	SetConfigTool = "mcp__mark__set_config"
)

// Self is implemented by hosts that can change and restart themselves.
type Self interface {
	RestartMark(ctx context.Context, then string) (string, error)
	UpdateMark(ctx context.Context, then string) (string, error)
	ReadConfig(ctx context.Context) (string, error)
	SetConfig(ctx context.Context, setting, value string) (string, error)
}

type selfIn struct {
	Then string `json:"then,omitempty" jsonschema:"what is left to do after the restart, for yourself: you get it back in this same conversation (e.g. check that the new button shows, then tell the user)"`
}

type setConfigIn struct {
	Setting string `json:"setting" jsonschema:"dotted path, e.g. terminal.shell"`
	Value   string `json:"value" jsonschema:"the new value, in YAML; empty removes the setting"`
}

func addSelf(server *mcp.Server, m Self) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "restart_mark",
		Description: "Restart Mark (yourself), for config changes to take effect. It happens when your turn ends, so end it right after calling this. " +
			"The user's terminals are not interrupted and this conversation goes on.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in selfIn) (*mcp.CallToolResult, any, error) {
		return result(m.RestartMark(ctx, in.Then))
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "update_mark",
		Description: "Install the changes made in Mark's own source: builds it, runs its checks and tests, puts it in place and restarts when your turn ends. " +
			"If something fails you get the errors and the running Mark stays as it was; if the new one does not start, the previous one comes back. " +
			"The user confirms with their code. Takes a minute or two.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in selfIn) (*mcp.CallToolResult, any, error) {
		defer keepAlive(ctx, req)()
		return result(m.UpdateMark(ctx, in.Then))
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "read_config",
		Description: "Read Mark's config (config.yaml). Secret values are hidden. config.example.yaml, in Mark's source, documents every setting.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return result(m.ReadConfig(ctx))
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "set_config",
		Description: "Change one setting of Mark's config. It is checked before it is saved, and applies after restart_mark. " +
			"The user confirms it; what decides who Mark obeys or what it may do asks for their code.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in setConfigIn) (*mcp.CallToolResult, any, error) {
		return result(m.SetConfig(ctx, in.Setting, in.Value))
	})
}
