package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func errorTrackingErrorsReadResult(ctx context.Context, args ErrorTrackingErrorsReadParams) (*mcp.CallToolResult, error) {
	out, err := errorTrackingErrorsRead(ctx, args)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("error tracking: encode result: %w", err)
	}
	result := mcpgrafana.NewToolResultText(string(body))
	if args.Operation == "inspect" {
		result.StructuredContent = out
	}
	return result, nil
}
