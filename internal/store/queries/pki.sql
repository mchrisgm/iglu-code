-- name: InsertInternalCA :exec
-- The first instance to start creates the CA; the others keep theirs out.
INSERT INTO internal_ca (cert_pem, key_sealed) VALUES (@cert_pem, @key_sealed)
ON CONFLICT (id) DO NOTHING;

-- name: InternalCA :one
SELECT cert_pem, key_sealed FROM internal_ca WHERE id = 1;

-- name: ResealInternalCA :execrows
UPDATE internal_ca SET key_sealed = @key_sealed WHERE id = 1 AND key_sealed = @was;
