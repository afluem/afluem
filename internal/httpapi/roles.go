package httpapi

import (
	"context"
	"net/http"

	"github.com/afluem/afluem/internal/store"
)

// adminOperations change the instance's infrastructure or security; only
// an admin may call them. A member reads everything, sends, and manages
// their own API keys, MCP clients and reports, which those operations
// check themselves.
var adminOperations = map[string]bool{
	"CreateIpPool": true, "DeleteIpPool": true, "AddIp": true, "AdoptIp": true,
	"MoveIp": true, "PauseIp": true, "ResumeIp": true, "ReplaceIp": true,
	"AddDomain": true, "UpdateDomain": true,
	"CreateProviderConnection": true, "VerifyProviderAccess": true, "PutProviderEventStream": true, "DisconnectProviderConnection": true,
	"CreateWebhook": true, "DeleteWebhook": true, "DisableWebhook": true, "EnableWebhook": true, "RedeliverWebhook": true,
	"RetryQueue": true, "PauseQueue": true, "ResumeQueue": true,
	"AddSuppression": true, "RemoveSuppression": true,
	"UpdateMtaStsSettings": true, "UpdateSignUpSettings": true,
}

// isAdmin reports whether the signed-in user of ctx is an admin.
func isAdmin(ctx context.Context) bool {
	user, _ := ctx.Value(userContext{}).(store.User)
	return user.Role == string(UserRoleAdmin)
}

// requireRole refuses an admin operation to a user who is not an admin.
func requireRole(ctx context.Context, operationID string) error {
	if adminOperations[operationID] && !isAdmin(ctx) {
		return problem{http.StatusForbidden, codeAdminRequired, "only an admin may do this; ask the admin of this instance"}
	}
	return nil
}
