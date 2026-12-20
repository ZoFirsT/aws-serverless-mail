// Command mailctl is the operator CLI until the admin API exists (#15):
// it adds domains, users and aliases to the mail table, creates each user's
// Cognito sign-in, and prints the DNS records a domain needs. It uses the
// caller's AWS credentials, for example AWS_PROFILE=mail (the operator
// permission set).
//
//	mailctl domain add [--catch-all info@example.com] example.com
//	mailctl user add [--quota-mb 5120] [--role USER] alice@example.com
//	mailctl user invite [--role USER] alice@example.com
//	mailctl alias add postmaster@example.com alice@example.com[,bob@example.com]
//	mailctl dns --dkim t1,t2,t3 [--mail-from bounce] [--dmarc-rua dmarc@example.com] example.com
//	mailctl domain dns-sync example.com
//	mailctl directory reindex
//	mailctl import [--yes] [--folder "Posteingang=inbox"] alice@example.com <export>
//
// "domain add" never replaces a domain, so it cannot lift a suspension (#47).
// "domain dns-sync" copies the domain's Easy DKIM tokens and MAIL FROM label
// from its SES identity into the table, so the admin API can show its DNS
// records. It only reads SES.
// "directory reindex" adds the directory entries the admin API lists (domain
// registry, mailbox and alias entries) to data written before they existed.
// It scans the table once and only creates missing entries, so it is safe to
// run again.
//
// "user add" creates the mailbox and its sign-in, and prints the temporary
// password to pass on. "user invite" creates the sign-in for a mailbox that has none,
// retries one that failed, or changes the role (without --role the role stays;
// neither command lifts a suspension). Roles: USER, DOMAIN_ADMIN, SUPER_ADMIN.
// The domain must exist first.
//
// "import" puts mail exported from another host into a mailbox (docs/import.md):
// an mbox or .eml file, or a folder of them. Without --yes it only shows what
// would go where. It is safe to run again: it imports what is new.
//
// TABLE_NAME, USER_POOL_ID and BUCKET_NAME override the defaults.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/config"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailimport"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	defaultTable    = "aws-serverless-mail-data"
	defaultUserPool = "aws-serverless-mail-users"
	defaultRegion   = "ap-southeast-1"
	bytesPerMB      = 1 << 20
)

// operator is the audit log's actor for changes made with mailctl.
var operator = store.SystemActor("mailctl")

var errUsage = errors.New("usage: mailctl domain add | domain dns-sync | user add | user invite | alias add | directory reindex | import | dns (see the package comment)")

// adminStore is the part of the store mailctl reads and writes.
type adminStore interface {
	CreateDomain(ctx context.Context, by store.Actor, d routing.Domain) error
	CreateUser(ctx context.Context, by store.Actor, u store.NewUser) (store.User, error)
	PutAlias(ctx context.Context, by store.Actor, email string, targets []string) error
	Reindex(ctx context.Context, scanner store.Scanner) (store.ReindexResult, error)
	SetDomainDNS(ctx context.Context, by store.Actor, name string, dns store.DomainDNS) error
	GetAddress(ctx context.Context, email string) (*routing.AddressEntry, error)
	GetDomain(ctx context.Context, name string) (*routing.Domain, error)
	GetPrincipal(ctx context.Context, sub string) (*auth.Principal, error)
	LinkPrincipal(ctx context.Context, by store.Actor, l auth.Link) error
}

// loginProvider creates a mailbox's sign-in (Cognito).
type loginProvider interface {
	CreateLogin(ctx context.Context, email, domain string) (cognito.Login, error)
}

// identityReader reads what SES set up for a domain.
type identityReader interface {
	DomainDNS(ctx context.Context, domain string) (store.DomainDNS, error)
}

type services struct {
	store      adminStore
	logins     loginProvider
	scanner    store.Scanner
	identities identityReader
	imports    importStore
	// objects opens the mail store; only an import that writes needs it.
	objects func(ctx context.Context) (mailimport.Objects, error)
}

type command func(ctx context.Context, svc services, args []string, out io.Writer) error

func main() {
	err := run(context.Background(), os.Args[1:], os.Stdout, openServices)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mailctl:", err)
		os.Exit(1)
	}
}

func openServices(ctx context.Context) (services, error) {
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(defaultRegion))
	if err != nil {
		return services{}, fmt.Errorf("load AWS config: %w", err)
	}
	db := dynamodb.NewFromConfig(cfg)
	mail := store.New(db, envOr("TABLE_NAME", defaultTable))
	return services{
		store:      mail,
		imports:    mail,
		logins:     &cognito.Logins{Client: cip.NewFromConfig(cfg), PoolName: defaultUserPool, PoolID: os.Getenv("USER_POOL_ID")},
		scanner:    db,
		identities: sesIdentities{client: sesv2.NewFromConfig(cfg), region: defaultRegion},
		objects: func(ctx context.Context) (mailimport.Objects, error) {
			bucket, err := mailBucket(ctx, sts.NewFromConfig(cfg))
			return ingest.S3Objects{Client: s3.NewFromConfig(cfg), Bucket: bucket}, err
		},
	}, nil
}

func run(ctx context.Context, args []string, out io.Writer, open func(context.Context) (services, error)) error {
	if len(args) >= 1 && args[0] == "dns" {
		return printDNS(args[1:], out)
	}
	if len(args) < 2 {
		return errUsage
	}
	cmd, rest := lookup(args[0]+" "+args[1]), args[2:]
	if args[0] == "import" {
		cmd, rest = importMail, args[1:]
	}
	if cmd == nil {
		return errUsage
	}
	svc, err := open(ctx)
	if err != nil {
		return err
	}
	return cmd(ctx, svc, rest, out)
}

func lookup(name string) command {
	switch name {
	case "domain add":
		return addDomain
	case "domain dns-sync":
		return syncDomainDNS
	case "user add":
		return addUser
	case "user invite":
		return inviteUser
	case "alias add":
		return addAlias
	case "directory reindex":
		return reindex
	default:
		return nil
	}
}

func addDomain(ctx context.Context, svc services, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("domain add", flag.ContinueOnError)
	catchAll := fs.String("catch-all", "", "address on the same domain that receives unknown recipients")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return errUsage
	}
	name := normalize(fs.Arg(0))
	d := routing.Domain{Name: name, Status: routing.DomainActive, Type: routing.DomainPrimary, CatchAll: normalize(*catchAll)}
	if err := svc.store.CreateDomain(ctx, operator, d); err != nil {
		if errors.Is(err, store.ErrDomainExists) {
			return fmt.Errorf("%w; its status is unchanged (if `mailctl directory reindex` never ran, run it to list the domain)", err)
		}
		return err
	}
	_, err := fmt.Fprintf(out, "domain %s is ACTIVE\n", name)
	return err
}

func syncDomainDNS(ctx context.Context, svc services, args []string, out io.Writer) error {
	if len(args) != 1 {
		return errUsage
	}
	name := normalize(args[0])
	if err := requireHosted(ctx, svc, name); err != nil {
		return err
	}
	dns, err := svc.identities.DomainDNS(ctx, name)
	if err != nil {
		return err
	}
	// Store only what the DNS table can show.
	_, err = dnsrecords.Required(dnsrecords.Params{Domain: name, Region: defaultRegion, DKIMTokens: dns.DKIMTokens, MailFromLabel: dns.MailFromLabel})
	if err != nil {
		return fmt.Errorf("SES returned DNS details the table cannot use: %w", err)
	}
	if err := svc.store.SetDomainDNS(ctx, operator, name, dns); err != nil {
		return fmt.Errorf("store the DNS details of %s: %w", name, err)
	}
	_, err = fmt.Fprintf(out, "domain %s: stored %d DKIM tokens and MAIL FROM label %q\n", name, len(dns.DKIMTokens), dns.MailFromLabel)
	return err
}

func addUser(ctx context.Context, svc services, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("user add", flag.ContinueOnError)
	quotaMB := fs.Int64("quota-mb", 0, "mailbox quota in MB (0 = unlimited)")
	roleName := fs.String("role", string(auth.RoleUser), "USER, DOMAIN_ADMIN or SUPER_ADMIN")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 || *quotaMB < 0 {
		return errUsage
	}
	role, err := auth.ParseRole(*roleName)
	if err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if err := requireDomain(ctx, svc, normalize(fs.Arg(0))); err != nil {
		return err
	}
	user, err := svc.store.CreateUser(ctx, operator, store.NewUser{Email: fs.Arg(0), QuotaBytes: *quotaMB * bytesPerMB})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "user %s created (id %s)\n", user.Email, user.ID); err != nil {
		return err
	}
	err = invite(ctx, svc, user.ID, user.Email, role, out)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrPrincipalConflict):
		return fmt.Errorf("mailbox created, but its sign-in is not: %w", err)
	default:
		return fmt.Errorf("mailbox created, but its sign-in is not; retry with `%s`: %w", retryCommand(user.Email, role), err)
	}
}

// retryCommand repeats the role, which "user invite" would otherwise not set.
func retryCommand(email string, role auth.Role) string {
	if role == auth.RoleUser {
		return "mailctl user invite " + email
	}
	return fmt.Sprintf("mailctl user invite --role %s %s", role, email)
}

// requireDomain stops before a mailbox or a Cognito user is created for a
// domain the table does not have, which nobody could sign in to.
func requireDomain(ctx context.Context, svc services, email string) error {
	_, name, _ := strings.Cut(email, "@")
	if name == "" {
		return fmt.Errorf("%w: %q", store.ErrInvalidEmail, email)
	}
	return requireHosted(ctx, svc, name)
}

// requireHosted fails with store.ErrNoSuchDomain unless the table has the domain.
func requireHosted(ctx context.Context, svc services, name string) error {
	domain, err := svc.store.GetDomain(ctx, name)
	if err != nil {
		return err
	}
	if domain == nil {
		return fmt.Errorf("%w: %s; add it with `mailctl domain add %s`", store.ErrNoSuchDomain, name, name)
	}
	return nil
}

func inviteUser(ctx context.Context, svc services, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("user invite", flag.ContinueOnError)
	roleName := fs.String("role", "", "USER, DOMAIN_ADMIN or SUPER_ADMIN (default: keep the current role; USER for a new sign-in)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return errUsage
	}
	var role auth.Role
	if *roleName != "" {
		parsed, err := auth.ParseRole(*roleName)
		if err != nil {
			return fmt.Errorf("%w: %w", errUsage, err)
		}
		role = parsed
	}
	email := normalize(fs.Arg(0))
	entry, err := svc.store.GetAddress(ctx, email)
	if err != nil {
		return err
	}
	if entry == nil || entry.Type != routing.AddressUser {
		return fmt.Errorf("%s is not a mailbox; create it with `mailctl user add`", email)
	}
	if err := requireDomain(ctx, svc, email); err != nil {
		return err
	}
	return invite(ctx, svc, entry.UserID, email, role, out)
}

// invite creates the Cognito user and links it to the mailbox. An empty role
// keeps the stored one, and a link never changes the status.
func invite(ctx context.Context, svc services, userID, email string, role auth.Role, out io.Writer) error {
	_, domain, _ := strings.Cut(email, "@")
	l, err := svc.logins.CreateLogin(ctx, email, domain)
	if err != nil {
		return err
	}
	err = svc.store.LinkPrincipal(ctx, operator, auth.Link{Sub: l.Sub, UserID: userID, Email: email, Domain: domain, Role: role})
	if err != nil {
		return err
	}
	p, err := svc.store.GetPrincipal(ctx, l.Sub)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("the principal of Cognito user %s is missing after the link", l.Sub)
	}
	how := "pass on this temporary password: " + l.TemporaryPassword
	if !l.Created {
		how = "linked the existing Cognito user; its password is unchanged (an admin can reset it in the webmail)"
	}
	_, err = fmt.Fprintf(out, "sign-in for %s is %s as %s: %s\n", email, p.Status, p.Role, how)
	return err
}

func addAlias(ctx context.Context, svc services, args []string, out io.Writer) error {
	if len(args) != 2 {
		return errUsage
	}
	targets := splitList(args[1])
	if len(targets) == 0 {
		return errUsage
	}
	alias := normalize(args[0])
	if err := svc.store.PutAlias(ctx, operator, alias, targets); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "alias %s -> %s\n", alias, strings.Join(targets, ", "))
	return err
}

func reindex(ctx context.Context, svc services, args []string, out io.Writer) error {
	if len(args) != 0 {
		return errUsage
	}
	r, err := svc.store.Reindex(ctx, svc.scanner)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "indexed %d domains, %d mailboxes and %d aliases; moved %d legacy directory entries; skipped %d malformed addresses\n", r.Domains, r.Users, r.Aliases, r.Moved, r.Skipped)
	return err
}

func printDNS(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("dns", flag.ContinueOnError)
	dkim := fs.String("dkim", "", "the three Easy DKIM tokens, comma separated")
	mailFrom := fs.String("mail-from", "", "custom MAIL FROM label (default bounce)")
	rua := fs.String("dmarc-rua", "", "DMARC aggregate report address (default dmarc@<domain>)")
	region := fs.String("region", defaultRegion, "SES region")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return errUsage
	}
	records, err := dnsrecords.Required(dnsrecords.Params{
		Domain: fs.Arg(0), Region: *region, DKIMTokens: splitList(*dkim), MailFromLabel: *mailFrom, DMARCReportTo: *rua,
	})
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, dnsrecords.BIND(records))
	return err
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := normalize(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
