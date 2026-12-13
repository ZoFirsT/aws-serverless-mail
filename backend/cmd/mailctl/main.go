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
//
// "user add" creates the mailbox and its sign-in; Cognito emails the
// invitation. "user invite" creates the sign-in for a mailbox that has none,
// or retries one that failed. Roles: USER, DOMAIN_ADMIN, SUPER_ADMIN.
// TABLE_NAME and USER_POOL_ID override the defaults.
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

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	defaultTable    = "aws-serverless-mail-data"
	defaultUserPool = "aws-serverless-mail-users"
	defaultRegion   = "ap-southeast-1"
	bytesPerMB      = 1 << 20
)

var errUsage = errors.New("usage: mailctl domain add | user add | user invite | alias add | dns (see the package comment)")

// adminStore is the part of the store mailctl reads and writes.
type adminStore interface {
	PutDomain(ctx context.Context, d routing.Domain) error
	CreateUser(ctx context.Context, u store.NewUser) (store.User, error)
	PutAddress(ctx context.Context, a routing.AddressEntry) error
	GetAddress(ctx context.Context, email string) (*routing.AddressEntry, error)
	GetPrincipal(ctx context.Context, sub string) (*auth.Principal, error)
	PutPrincipal(ctx context.Context, p auth.Principal) error
}

// loginProvider creates a mailbox's sign-in (Cognito).
type loginProvider interface {
	CreateLogin(ctx context.Context, email, domain string) (login, error)
}

type services struct {
	store  adminStore
	logins loginProvider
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
	return services{
		store:  store.New(dynamodb.NewFromConfig(cfg), envOr("TABLE_NAME", defaultTable)),
		logins: &cognitoLogins{client: cip.NewFromConfig(cfg), poolName: defaultUserPool, poolID: os.Getenv("USER_POOL_ID")},
	}, nil
}

func run(ctx context.Context, args []string, out io.Writer, open func(context.Context) (services, error)) error {
	if len(args) >= 1 && args[0] == "dns" {
		return printDNS(args[1:], out)
	}
	if len(args) < 2 {
		return errUsage
	}
	cmd := lookup(args[0] + " " + args[1])
	if cmd == nil {
		return errUsage
	}
	svc, err := open(ctx)
	if err != nil {
		return err
	}
	return cmd(ctx, svc, args[2:], out)
}

func lookup(name string) command {
	switch name {
	case "domain add":
		return addDomain
	case "user add":
		return addUser
	case "user invite":
		return inviteUser
	case "alias add":
		return addAlias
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
	if err := svc.store.PutDomain(ctx, d); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "domain %s is ACTIVE\n", name)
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
	user, err := svc.store.CreateUser(ctx, store.NewUser{Email: fs.Arg(0), QuotaBytes: *quotaMB * bytesPerMB})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "user %s created (id %s)\n", user.Email, user.ID); err != nil {
		return err
	}
	if err := invite(ctx, svc, user.ID, user.Email, role, out); err != nil {
		return fmt.Errorf("mailbox created, but its sign-in is not; retry with `mailctl user invite %s`: %w", user.Email, err)
	}
	return nil
}

func inviteUser(ctx context.Context, svc services, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("user invite", flag.ContinueOnError)
	roleName := fs.String("role", string(auth.RoleUser), "USER, DOMAIN_ADMIN or SUPER_ADMIN")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return errUsage
	}
	role, err := auth.ParseRole(*roleName)
	if err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	email := normalize(fs.Arg(0))
	entry, err := svc.store.GetAddress(ctx, email)
	if err != nil {
		return err
	}
	if entry == nil || entry.Type != routing.AddressUser {
		return fmt.Errorf("%s is not a mailbox; create it with `mailctl user add`", email)
	}
	return invite(ctx, svc, entry.UserID, email, role, out)
}

// invite creates the Cognito user and links it to the mailbox. A principal
// that exists keeps its status, so a retried invite never lifts a suspension.
func invite(ctx context.Context, svc services, userID, email string, role auth.Role, out io.Writer) error {
	_, domain, _ := strings.Cut(email, "@")
	l, err := svc.logins.CreateLogin(ctx, email, domain)
	if err != nil {
		return err
	}
	status := auth.StatusActive
	existing, err := svc.store.GetPrincipal(ctx, l.Sub)
	if err != nil {
		return err
	}
	if existing != nil {
		status = existing.Status
	}
	p := auth.Principal{Sub: l.Sub, UserID: userID, Email: email, Domain: domain, Role: role, Status: status}
	if err := svc.store.PutPrincipal(ctx, p); err != nil {
		return err
	}
	how := "Cognito emailed the invitation with a temporary password"
	if !l.Created {
		how = "linked the existing Cognito user; no email sent"
	}
	_, err = fmt.Fprintf(out, "sign-in for %s is %s as %s: %s\n", email, status, role, how)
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
	if err := svc.store.PutAddress(ctx, routing.AddressEntry{Email: alias, Type: routing.AddressAlias, Targets: targets}); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "alias %s -> %s\n", alias, strings.Join(targets, ", "))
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
