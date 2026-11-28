package repository

import (
	"context"
)

// ActivePermissionCodes reads current RBAC grants from the database. It is
// used by entry points that need revocations to take effect across replicas
// without waiting for the REST permission cache.
func (r *UserRoleRepository) ActivePermissionCodes(ctx context.Context, userUID string) ([]string, error) {
	var codes []string
	err := r.db.SelectContext(ctx, &codes, `
		SELECT DISTINCT p.code
		FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id AND r.is_active = TRUE
		JOIN role_permissions rp ON rp.role_id = r.id
		JOIN permissions p ON p.id = rp.permission_id AND p.is_active = TRUE
		JOIN permission_spaces ps ON ps.id = p.space_id AND ps.is_active = TRUE
		WHERE u.uid = ? AND u.freezed = FALSE`, userUID)
	return codes, err
}
