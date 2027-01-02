package ports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/noodlensk/shopping-list/internal/auth"
	"github.com/noodlensk/shopping-list/internal/grocery/app"
	"github.com/noodlensk/shopping-list/internal/grocery/app/command"
	"github.com/noodlensk/shopping-list/internal/grocery/app/query"
	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
	"go.uber.org/zap"
)

const mcpInstructions = `The shopping list this household shares; the same list is shown in Telegram.
Item names are short and usually in Russian. Keep the user's language and wording, one product per item.
Names match regardless of case. Call get_list before set_bought when you are not sure how an item is written.`

// claudeNetworks are the addresses Anthropic publishes for connectors:
// https://platform.claude.com/docs/en/api/ip-addresses
var claudeNetworks = []netip.Prefix{
	netip.MustParsePrefix("160.79.104.0/21"),
	netip.MustParsePrefix("153.61.216.0/21"),
}

type mcpTools struct {
	app     *app.Application
	changed func()
}

// NewMCPHandler serves the list to Claude, together with the login that guards it. It has to run
// behind a reverse proxy that sets X-Forwarded-For. changed is called after every change.
func NewMCPHandler(application *app.Application, login *auth.Server, changed func(), logger *zap.SugaredLogger) http.Handler {
	server := newMCPServer(mcpTools{app: application, changed: changed})

	var endpoint http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true,
		DisableLocalhostProtection: true, // the token protects it
	})

	deviceEndpoint := sdkauth.RequireBearerToken(login.VerifyDevice, &sdkauth.RequireBearerTokenOptions{})(endpoint)

	endpoint = onlyClaude(logger, sdkauth.RequireBearerToken(login.Verify, &sdkauth.RequireBearerTokenOptions{
		ResourceMetadataURL: login.ResourceMetadataURL(),
	})(endpoint))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/mcp", endpoint)
	mux.Handle("/device/mcp", deviceEndpoint)
	login.Register(mux, func(next http.Handler) http.Handler { return onlyClaude(logger, next) })

	return mux
}

func onlyClaude(logger *zap.SugaredLogger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addr := auth.ClientAddr(r)
		allowed := slices.ContainsFunc(claudeNetworks, func(n netip.Prefix) bool { return n.Contains(addr) })

		if allowed {
			next.ServeHTTP(w, r)

			return
		}

		logger.Warnw("Address refused", "path", r.URL.Path, "address", addr.String())
		http.Error(w, "forbidden", http.StatusForbidden)
	})
}

func newMCPServer(t mcpTools) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "shopping-list", Version: "1.0.0"}, &mcp.ServerOptions{Instructions: mcpInstructions})
	yes, no := true, false

	mcp.AddTool(server, &mcp.Tool{
		Name: "get_list", Description: "Show the shopping list. Items still to buy come first.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no},
	}, t.getList)
	mcp.AddTool(server, &mcp.Tool{
		Name: "add_items",
		Description: "Add items to the shopping list. An item that is already there is not added twice, " +
			"and one that was marked as bought goes back on the list.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no},
	}, t.addItems)
	mcp.AddTool(server, &mcp.Tool{
		Name: "set_bought", Description: "Mark items as bought, or as not bought. Bought items stay visible until clear_bought.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no},
	}, t.setBought)
	mcp.AddTool(server, &mcp.Tool{
		Name: "clear_bought", Description: "Remove all items marked as bought. This cannot be undone.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
	}, t.clearBought)

	return server
}

type listOut struct {
	Items []itemOut `json:"items"`
}

type itemOut struct {
	Name   string `json:"name"`
	Bought bool   `json:"bought"`
}

func (t mcpTools) getList(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, listOut, error) {
	items, err := t.app.Queries.GetItems.Handle(ctx, query.GetItems{})
	if err != nil {
		return nil, listOut{}, err
	}

	out := listOut{Items: []itemOut{}}
	for _, i := range items {
		out.Items = append(out.Items, itemOut{Name: i.Name, Bought: i.Bought})
	}

	return nil, out, nil
}

var errNoNames = errors.New("give at least one name")

type addIn struct {
	Names []string `json:"names" jsonschema:"one product per entry, for example Молоко"`
}

type addOut struct {
	Results []addedOut `json:"results"`
}

type addedOut struct {
	Name   string             `json:"name" jsonschema:"as the list spells it"`
	Result command.AddOutcome `json:"result" jsonschema:"added, already_listed or back_on_list (it was marked as bought)"`
}

func (t mcpTools) addItems(ctx context.Context, _ *mcp.CallToolRequest, in addIn) (*mcp.CallToolResult, addOut, error) {
	if len(in.Names) == 0 {
		return nil, addOut{}, errNoNames
	}

	// All names are checked first, so that a bad one does not leave half of them added.
	for _, name := range in.Names {
		if _, err := command.CleanName(name); err != nil {
			return nil, addOut{}, fmt.Errorf("nothing added, %.50q: %w", name, err)
		}
	}

	var out addOut

	for _, name := range in.Names {
		added, err := t.app.Commands.AddItem.Handle(ctx, command.AddItem{Name: name})
		if err != nil {
			return nil, addOut{}, fmt.Errorf("add %q: %w", name, err)
		}

		if added.Outcome != command.AlreadyListed {
			t.changed()
		}

		out.Results = append(out.Results, addedOut{Name: added.Name, Result: added.Outcome})
	}

	return nil, out, nil
}

type boughtIn struct {
	Names  []string `json:"names" jsonschema:"names of items on the list"`
	Bought bool     `json:"bought" jsonschema:"true marks them as bought, false puts them back"`
}

type boughtOut struct {
	Updated  []string `json:"updated"`
	NotFound []string `json:"not_found" jsonschema:"names that are not on the list"`
}

func (t mcpTools) setBought(ctx context.Context, _ *mcp.CallToolRequest, in boughtIn) (*mcp.CallToolResult, boughtOut, error) {
	if len(in.Names) == 0 {
		return nil, boughtOut{}, errNoNames
	}

	out := boughtOut{Updated: []string{}, NotFound: []string{}}

	for _, name := range in.Names {
		err := t.app.Commands.SetBought.Handle(ctx, command.SetBought{Name: name, Bought: in.Bought})

		var notFound list.NotFoundError
		if errors.As(err, &notFound) {
			out.NotFound = append(out.NotFound, name)

			continue
		}

		if err != nil {
			return nil, boughtOut{}, fmt.Errorf("update %q: %w", name, err)
		}

		t.changed()

		out.Updated = append(out.Updated, name)
	}

	return nil, out, nil
}

type clearOut struct {
	Removed []string `json:"removed"`
}

func (t mcpTools) clearBought(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, clearOut, error) {
	removed, err := t.app.Commands.RemoveCompletedItems.Handle(ctx, command.RemoveCompetedItems{})
	if len(removed) > 0 {
		t.changed()
	}

	if err != nil {
		return nil, clearOut{}, err
	}

	return nil, clearOut{Removed: append([]string{}, removed...)}, nil
}
