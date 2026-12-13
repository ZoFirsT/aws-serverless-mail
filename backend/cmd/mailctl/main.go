// Command mailctl is the operator CLI until the admin API exists (#15):
// it adds domains, users and aliases to the mail table and prints the DNS
// records a domain needs. It uses the caller's AWS credentials, for example
// AWS_PROFILE=mail (the operator permission set).
//
//	mailctl domain add [--catch-all info@example.com] example.com
//	mailctl user add [--quota-mb 5120] alice@example.com
//	mailctl alias add postmaster@example.com alice@example.com[,bob@example.com]
//	mailctl dns --dkim t1,t2,t3 [--mail-from bounce] [--dmarc-rua dmarc@example.com] example.com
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
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

const (
	defaultTable  = "aws-serverless-mail-data"
	defaultRegion = "ap-southeast-1"
	bytesPerMB    = 1 << 20
)

var errUsage = errors.New("usage: mailctl domain add | user add | alias add | dns (see the package comment)")

// adminStore is the part of the store mailctl writes to.
type adminStore interface {
	PutDomain(ctx context.Context, d routing.Domain) error
	CreateUser(ctx context.Context, u store.NewUser) (store.User, error)
	PutAddress(ctx context.Context, a routing.AddressEntry) error
}

func main() {
	err := run(context.Background(), os.Args[1:], os.Stdout, openStore)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mailctl:", err)
		os.Exit(1)
	}
}

func openStore(ctx context.Context) (adminStore, error) {
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(defaultRegion))
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	table := os.Getenv("TABLE_NAME")
	if table == "" {
		table = defaultTable
	}
	return store.New(dynamodb.NewFromConfig(cfg), table), nil
}

func run(ctx context.Context, args []string, out io.Writer, open func(context.Context) (adminStore, error)) error {
	if len(args) >= 1 && args[0] == "dns" {
		return printDNS(args[1:], out)
	}
	if len(args) < 2 || args[1] != "add" {
		return errUsage
	}
	s, err := open(ctx)
	if err != nil {
		return err
	}
	switch args[0] {
	case "domain":
		return addDomain(ctx, s, args[2:], out)
	case "user":
		return addUser(ctx, s, args[2:], out)
	case "alias":
		return addAlias(ctx, s, args[2:], out)
	default:
		return errUsage
	}
}

func addDomain(ctx context.Context, s adminStore, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("domain add", flag.ContinueOnError)
	catchAll := fs.String("catch-all", "", "address on the same domain that receives unknown recipients")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return errUsage
	}
	name := normalize(fs.Arg(0))
	d := routing.Domain{Name: name, Status: routing.DomainActive, Type: routing.DomainPrimary, CatchAll: normalize(*catchAll)}
	if err := s.PutDomain(ctx, d); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "domain %s is ACTIVE\n", name)
	return err
}

func addUser(ctx context.Context, s adminStore, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("user add", flag.ContinueOnError)
	quotaMB := fs.Int64("quota-mb", 0, "mailbox quota in MB (0 = unlimited)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 || *quotaMB < 0 {
		return errUsage
	}
	user, err := s.CreateUser(ctx, store.NewUser{Email: fs.Arg(0), QuotaBytes: *quotaMB * bytesPerMB})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "user %s created (id %s)\n", user.Email, user.ID)
	return err
}

func addAlias(ctx context.Context, s adminStore, args []string, out io.Writer) error {
	if len(args) != 2 {
		return errUsage
	}
	targets := splitList(args[1])
	if len(targets) == 0 {
		return errUsage
	}
	alias := normalize(args[0])
	if err := s.PutAddress(ctx, routing.AddressEntry{Email: alias, Type: routing.AddressAlias, Targets: targets}); err != nil {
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
