-- Store only SHA-256 hashes of session tokens.
UPDATE sessions
   SET token = encode(sha256(convert_to(token, 'UTF8')), 'hex')
 WHERE token !~ '^[0-9a-f]{64}$';
