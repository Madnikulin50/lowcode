// Минт JWT для test13: access jti из auth_oa2tokens + HS512(AUTH_JWT_SECRET).
import { execFileSync } from 'node:child_process'
import { createHmac } from 'node:crypto'
const dsn = process.env.COMPOSE_DSN || 'postgres://postgres:Zse45rdx@127.0.0.1:5432/test13?sslmode=disable'
const secret = process.env.AUTH_JWT_SECRET
if (!secret) throw new Error('AUTH_JWT_SECRET required')
const row = execFileSync('psql', [dsn, '-tA', '-c', "SELECT access || E'\\t' || rel_user || E'\\t' || COALESCE(rel_client::text,'0') FROM auth_oa2tokens WHERE expires_at > now() AND access <> '' ORDER BY expires_at DESC, created_at DESC LIMIT 1"], { encoding: 'utf8' }).trim()
const [jti, userID, clientID] = row.split('\t')
const extra = execFileSync('psql', [dsn, '-tA', '-c', "SELECT string_agg(id::text, ',') FROM roles WHERE handle IN ('authenticated','super-admin') AND deleted_at IS NULL"], { encoding: 'utf8' }).trim()
const now = Math.floor(Date.now() / 1000)
const payload = { jti, sub: String(userID), exp: now + 24 * 3600, iat: now, iss: 'cortezaproject.org', clientID: String(clientID || '0'), scope: 'profile api', roles: extra.split(',') }
const b64 = o => Buffer.from(JSON.stringify(o)).toString('base64url')
const data = b64({ alg: 'HS512', typ: 'JWT' }) + '.' + b64(payload)
console.log(data + '.' + createHmac('sha512', secret).update(data).digest('base64url'))
