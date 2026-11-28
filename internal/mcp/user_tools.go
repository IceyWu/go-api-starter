package mcp

import (
	"context"
	"encoding/json"
	"errors"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"go-api-starter/internal/model"
	"go-api-starter/internal/platform/response"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
)

type userProfile struct {
	UID       string  `json:"uid"`
	Username  *string `json:"username,omitempty"`
	AvatarURL string  `json:"avatar_url,omitempty"`
}

func profile(user *model.User) userProfile {
	result := userProfile{UID: user.UID, Username: user.Username}
	if user.AvatarFile != nil {
		result.AvatarURL = user.AvatarFile.URL
	}
	return result
}

type listUsersInput struct {
	Page     *int `json:"page,omitempty"`
	PageSize *int `json:"page_size,omitempty"`
}

func userTools(users service.UserServiceInterface) []toolDefinition {
	return []toolDefinition{
		defineTool(&sdk.Tool{
			Name: "get_my_profile", Description: "Get the profile of the account associated with this MCP token.",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
		}, "", func(ctx context.Context, identity repository.MCPTokenIdentity, _ struct{}) (*userProfile, error) {
			user, err := users.GetByUID(ctx, identity.UserUID)
			if err != nil {
				return nil, err
			}
			if user.Freezed {
				return nil, errors.New("user is frozen")
			}
			output := profile(user)
			return &output, nil
		}),
		defineTool(&sdk.Tool{
			Name: "list_users", Description: "List basic user profiles by page. Requires user.read.",
			InputSchema: json.RawMessage(`{
                "type": "object",
                "properties": {
                    "page": {"type": "integer", "minimum": 1, "maximum": 1000000, "description": "Page number, starting at 1 (default 1)."},
                    "page_size": {"type": "integer", "minimum": 1, "maximum": 100, "description": "Number of users per page (default 10)."}
                },
                "additionalProperties": false
            }`),
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
		}, model.PermissionUserRead, func(ctx context.Context, _ repository.MCPTokenIdentity, input listUsersInput) (*response.PageResult[userProfile], error) {
			pagination := response.Pagination{}
			if input.Page != nil {
				pagination.Page = *input.Page
			}
			if input.PageSize != nil {
				pagination.PageSize = *input.PageSize
			}
			page, total, err := users.List(ctx, pagination.GetOffset(), pagination.GetPageSize(), pagination.GetSort())
			if err != nil {
				return nil, err
			}

			profiles := make([]userProfile, len(page))
			for i := range page {
				profiles[i] = profile(&page[i])
			}
			return response.NewPageResult(profiles, total, pagination.GetPage(), pagination.GetPageSize()), nil
		}),
	}
}
