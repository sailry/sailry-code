// Package databases executes operations against external PostgreSQL, MySQL and
// SQLite databases. Execution is adapted from sailry-code 67ae9fa0
// sailry-connections.
package databases

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	maxSQLBytes        = 64 * 1024
	maxRowLimit        = 10_000
	maxTimeoutMS       = 3_600_000
	maxResultBytes     = min(512*1024, protocol.NativeModuleJSONLimit-4096)
	resultWrapperBytes = 80
)

// Query is one SQL statement with its result and time limits.
type Query struct {
	SQL       string
	RowLimit  uint32
	TimeoutMS uint64
}

// SSH is the saved SSH connection that tunnels a PostgreSQL or MySQL operation.
type SSH struct {
	Profile    protocol.SshProfile
	Credential protocol.SshCredential
}

// Browse selects a catalog read. A nil Database lists databases; otherwise the
// tables of the database already selected in the profile connection are listed.
type Browse struct {
	Database *string
}

// Operation is one database request. Browse reads the catalog, Query runs one
// statement, and neither checks the connection. Storage is the Node profile
// directory that SQLite paths may not enter.
type Operation struct {
	Profile  protocol.DatabaseProfile
	Password protocol.Secret
	SSH      *SSH
	Query    *Query
	Browse   *Browse
	Storage  string
}

// Execute runs the operation until it completes, its query timeout elapses or
// ctx is cancelled. Every returned error is a *protocol.Fault.
func Execute(ctx context.Context, operation Operation) (protocol.DatabaseOutcome, error) {
	if operation.Browse != nil {
		return browse(ctx, operation)
	}
	query := Query{SQL: "SELECT 1", RowLimit: 1, TimeoutMS: 30_000}
	if operation.Query != nil {
		query = *operation.Query
		if strings.TrimSpace(query.SQL) == "" || len(query.SQL) > maxSQLBytes ||
			query.RowLimit < 1 || query.RowLimit > maxRowLimit ||
			query.TimeoutMS < 1 || query.TimeoutMS > maxTimeoutMS {
			return protocol.DatabaseOutcome{}, invalid("invalid database query or limit")
		}
	}
	if ctx.Err() != nil {
		return protocol.DatabaseOutcome{}, fault(protocol.ErrorCodeCancelled, "Database operation cancelled before execution")
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, time.Duration(query.TimeoutMS)*time.Millisecond)
	defer cancel()
	result, err := run(ctx, operation, query)
	if err != nil {
		if operation.Query == nil && operation.Browse == nil && errors.Is(parent.Err(), context.Canceled) {
			return protocol.DatabaseOutcome{}, fault(protocol.ErrorCodeCancelled, "Database connection test cancelled")
		}
		// Drivers know whether SQL was sent. Connection and preparation
		// failures stay definite even when the operation deadline has expired.
		return protocol.DatabaseOutcome{}, err
	}
	if operation.Query == nil {
		return protocol.DatabaseOutcome{Kind: "connected"}, nil
	}
	return protocol.DatabaseOutcome{Kind: "query", Data: result}, nil
}

func run(ctx context.Context, operation Operation, query Query) (protocol.DatabaseResultSet, error) {
	target, err := resolve(operation.Profile.Connection)
	if err != nil {
		return protocol.DatabaseResultSet{}, err
	}
	if target.engine == protocol.DatabaseEngineSqlite && target.path != "" {
		return runSQLite(ctx, operation, target.path, query)
	}
	dial, release, err := openTransport(ctx, operation.SSH, target.tunnel)
	if err != nil {
		return protocol.DatabaseResultSet{}, err
	}
	defer release()
	switch target.engine {
	case protocol.DatabaseEngineMysql:
		return runMySQL(ctx, operation, target, query, dial)
	case protocol.DatabaseEnginePostgres:
		return runPostgres(ctx, operation, target, query, dial)
	default:
		return protocol.DatabaseResultSet{}, invalid("invalid database engine")
	}
}

// endpoint is the driver view of a saved connection.
type endpoint struct {
	engine protocol.DatabaseEngine
	server protocol.DatabaseServer
	path   string
	tunnel bool
}

func resolve(connection protocol.DatabaseConnection) (endpoint, error) {
	switch data := connection.Data.(type) {
	case protocol.DatabaseConnectionSqlitePayload:
		return sqliteEndpoint(data)
	case *protocol.DatabaseConnectionSqlitePayload:
		return sqliteEndpoint(*data)
	case protocol.DatabaseConnectionSocketPayload:
		return socketEndpoint(data), nil
	case *protocol.DatabaseConnectionSocketPayload:
		return socketEndpoint(*data), nil
	case protocol.DatabaseConnectionSshPayload:
		return sshEndpoint(data), nil
	case *protocol.DatabaseConnectionSshPayload:
		return sshEndpoint(*data), nil
	case protocol.DatabaseConnectionNetworkPayload:
		return networkEndpoint(data), nil
	case *protocol.DatabaseConnectionNetworkPayload:
		return networkEndpoint(*data), nil
	default:
		return endpoint{}, invalid("invalid database connection")
	}
}

func sqliteEndpoint(data protocol.DatabaseConnectionSqlitePayload) (endpoint, error) {
	if data.Path == "" {
		return endpoint{}, invalid("Database filename is missing")
	}
	return endpoint{engine: protocol.DatabaseEngineSqlite, path: data.Path}, nil
}

func socketEndpoint(data protocol.DatabaseConnectionSocketPayload) endpoint {
	return endpoint{engine: data.Engine, server: protocol.DatabaseServer{
		Host: "localhost", Port: data.Port, Database: data.Database, Username: data.Username,
		Tls: protocol.DatabaseTlsDisable, Socket: &data.Path,
	}}
}

func sshEndpoint(data protocol.DatabaseConnectionSshPayload) endpoint {
	return endpoint{engine: data.Engine, tunnel: true, server: protocol.DatabaseServer{
		Host: data.Host, Port: data.Port, Database: data.Database, Username: data.Username, Tls: data.Tls,
	}}
}

func networkEndpoint(data protocol.DatabaseConnectionNetworkPayload) endpoint {
	return endpoint{engine: data.Engine, server: protocol.DatabaseServer{
		Host: data.Host, Port: data.Port, Database: data.Database, Username: data.Username, Tls: data.Tls,
	}}
}

// rows retains result rows within the row and encoded-size limits. Drivers keep
// reading after truncation so the response is drained.
type rows struct {
	result protocol.DatabaseResultSet
	limit  int
	bytes  int
}

func newRows(columns []string, limit uint32) (*rows, error) {
	if columns == nil {
		columns = []string{}
	}
	encoded, err := json.Marshal(columns)
	if err != nil {
		return nil, queryError(err)
	}
	initial := resultWrapperBytes + len(encoded)
	if initial > maxResultBytes {
		return nil, invalid("database column metadata exceeds the result limit")
	}
	return &rows{
		result: protocol.DatabaseResultSet{Columns: columns, Rows: [][]protocol.DatabaseValue{}},
		limit:  int(limit),
		bytes:  initial,
	}, nil
}

// retain reports whether another row can still be kept; a refused row marks the
// result truncated without being converted.
func (set *rows) retain() bool {
	if set.result.Truncated || len(set.result.Rows) >= set.limit {
		set.result.Truncated = true
		return false
	}
	return true
}

func (set *rows) push(row []protocol.DatabaseValue) error {
	comma := 0
	if len(set.result.Rows) > 0 {
		comma = 1
	}
	lowerBound := comma
	for _, cell := range row {
		switch value := cell.Data.(type) {
		case string:
			lowerBound += len(value)
		case protocol.Bytes:
			lowerBound += len(value)
		}
		if set.bytes+lowerBound > maxResultBytes {
			set.result.Truncated = true
			return nil
		}
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		return queryError(err)
	}
	if set.bytes+comma+len(encoded) > maxResultBytes {
		set.result.Truncated = true
		return nil
	}
	set.bytes += comma + len(encoded)
	set.result.Rows = append(set.result.Rows, row)
	return nil
}

func nullValue() protocol.DatabaseValue { return protocol.DatabaseValue{Kind: "null"} }

func integerValue(value int64) protocol.DatabaseValue {
	return protocol.DatabaseValue{Kind: "integer", Data: value}
}

func realValue(value string) protocol.DatabaseValue {
	return protocol.DatabaseValue{Kind: "real", Data: value}
}

func textValue(value string) protocol.DatabaseValue {
	return protocol.DatabaseValue{Kind: "text", Data: value}
}

func blobValue(value []byte) protocol.DatabaseValue {
	return protocol.DatabaseValue{Kind: "blob", Data: protocol.Bytes(value)}
}

func fault(code protocol.ErrorCode, message string) error {
	return &protocol.Fault{Code: code, Message: message}
}

func invalid(message string) error {
	return fault(protocol.ErrorCodeInvalidRequest, message)
}

func queryError(detail any) error {
	return invalid(fmt.Sprintf("Database query failed: %v", detail))
}

var networkDetailsTemplate = func() protocol.Fault {
	var decoded protocol.Fault
	_ = json.Unmarshal([]byte(`{"code":"unavailable","message":"","details":{"kind":"network"}}`), &decoded)
	return decoded
}()

func networkFault(message string) error {
	f := networkDetailsTemplate
	f.Code = protocol.ErrorCodeUnavailable
	f.Message = message
	return &f
}

func asNetworkUnavailable(err error) error {
	var f *protocol.Fault
	if errors.As(err, &f) && f != nil && f.Code == protocol.ErrorCodeUnavailable && f.Details == nil {
		copy := *f
		copy.Details = networkDetailsTemplate.Details
		return &copy
	}
	return err
}

func unavailable() error {
	return networkFault("Database connection failed")
}

func unknown() error {
	return fault(protocol.ErrorCodeOutcomeUnknown, "Database completion is uncertain; inspect the database before retrying")
}

func connectionError(err error, password protocol.Secret) error {
	detail := describeConnectionError(err)
	message := redactDatabaseSecrets("Database connection failed: "+detail, password)
	return networkFault(message)
}

func describeConnectionError(err error) string {
	if err == nil {
		return "unable to establish connection"
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "28P01", "28000":
			return "authentication failed; check the username and password"
		case "3D000":
			return "database does not exist; check the database name"
		case "53300":
			return "server has too many active connections"
		default:
			if msg := sanitizeSingleLine(pgErr.Message); msg != "" {
				return msg
			}
		}
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		switch myErr.Number {
		case 1045:
			return "authentication failed; check the username and password"
		case 1049:
			return "database does not exist; check the database name"
		case 1040:
			return "server has too many active connections"
		case 1130:
			return "client host is not permitted by the database server"
		default:
			if msg := sanitizeSingleLine(myErr.Message); msg != "" {
				return msg
			}
		}
	}
	// Strip pgconn.ConnectError's config prefix ("failed to connect to `user=... database=...`: ...")
	// so driver config fragments never leak into user-facing diagnostics.
	var pgConnect *pgconn.ConnectError
	if errors.As(err, &pgConnect) && pgConnect.Unwrap() != nil {
		err = pgConnect.Unwrap()
	}
	var certVerify *tls.CertificateVerificationError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	switch {
	case strings.Contains(err.Error(), "server does not support TLS"):
		return "server does not support TLS; change TLS mode or enable TLS on the server"
	case strings.Contains(err.Error(), "invalid TLS negotiation response"):
		return "server sent an invalid TLS negotiation response; check the port and TLS mode"
	case errors.As(err, &certVerify), errors.As(err, &unknownAuth), errors.As(err, &hostErr), errors.As(err, &certInvalid):
		return "TLS certificate verification failed; check the hostname and server certificate"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsTimeout {
			return "DNS lookup timed out; check the hostname and network"
		}
		return "could not resolve database host; check the hostname"
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return "connection timed out; check the host, port, and firewall rules"
	}
	if errors.Is(err, context.Canceled) {
		return "connection attempt was interrupted"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if opErr.Net == "unix" && errors.Is(opErr, fs.ErrNotExist) {
			return "Unix socket does not exist; check the socket path"
		}
		if errors.Is(opErr, syscall.ECONNREFUSED) {
			return "connection refused; verify the database server is running and check the host and port"
		}
		return "could not reach the database server; check the host, port, and network"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, mysql.ErrInvalidConn) {
		return "server closed the connection during handshake; check the port and TLS settings"
	}
	if cleaned := sanitizeSingleLine(err.Error()); cleaned != "" {
		return cleaned
	}
	return "unable to establish connection"
}

func sanitizeSingleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func redactDatabaseSecrets(message string, password protocol.Secret) string {
	if raw := password.Expose(); raw != "" {
		for _, variant := range []string{
			raw,
			url.QueryEscape(raw),
			url.PathEscape(raw),
			strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`).Replace(raw),
		} {
			if variant != "" {
				message = strings.ReplaceAll(message, variant, "[redacted]")
			}
		}
	}
	var out strings.Builder
	for i, token := range strings.Fields(message) {
		if i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(redactCredentialToken(token))
	}
	return out.String()
}

func redactCredentialToken(token string) string {
	if scheme := strings.Index(token, "://"); scheme >= 0 {
		rest := token[scheme+3:]
		end := strings.IndexAny(rest, "/?#")
		authority := rest
		suffix := ""
		if end >= 0 {
			authority, suffix = rest[:end], rest[end:]
		}
		if at := strings.LastIndexByte(authority, '@'); at >= 0 {
			token = token[:scheme+3] + "[redacted]" + authority[at:] + suffix
		}
		if q := strings.IndexByte(token, '?'); q >= 0 {
			token = token[:q] + "?[redacted]"
		}
	}
	lower := strings.ToLower(token)
	for _, key := range []string{"password=", "passwd=", "pwd=", "secret=", "token="} {
		if idx := strings.Index(lower, key); idx >= 0 {
			eq := idx + len(key)
			prefix := token[:eq]
			trail := ""
			if end := strings.IndexAny(token[eq:], ",;)'\""); end >= 0 {
				trail = token[eq+end:]
			}
			return prefix + "[redacted]" + trail
		}
	}
	return token
}
