-- name: GetUserForLogin :one
SELECT id, name, username, role, password_hash
FROM users
WHERE username = sqlc.arg(username)
  AND active = true;

-- name: GetActiveUser :one
SELECT id, name, username, role
FROM users
WHERE id = sqlc.arg(id)
  AND active = true;
