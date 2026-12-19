#!/usr/bin/env bash
# Hide live identifiers in CI output before it reaches the public log or the
# step summary (ADR-013). GitHub masks a secret only as a whole and never in
# step summaries, so this filter is the one place that redacts them.
#
# Reads stdin and writes stdout, unbuffered. Uses these variables when set:
# AUTH_MAIL_FROM, ALERT_EMAIL, WEB_DOMAIN, WEB_CERTIFICATE_ARN.
set -euo pipefail

exec perl -pe '
  BEGIN {
    $| = 1;
    my $from = $ENV{AUTH_MAIL_FROM} // "";
    my ($mail_domain) = $from =~ /\@(.+)$/;
    # Longest values first, so a full address is replaced before its domain.
    @literals = grep { defined $_->[0] && length $_->[0] } (
      [$ENV{WEB_CERTIFICATE_ARN}, "<web-certificate>"],
      [$ENV{ALERT_EMAIL},         "<alert-email>"],
      [$from,                     "<mail-from>"],
      [$ENV{WEB_DOMAIN},          "<web-host>"],
      [$mail_domain,              "<mail-domain>"],
    );
  }
  for my $l (@literals) { s/\Q$l->[0]\E/$l->[1]/gi }
  s/\b[a-z0-9]+\.cloudfront\.net\b/<cdn-host>/gi;
  s/\b[a-z0-9]{10}(\.execute-api\.)/<api-id>$1/gi;
  s/\b([a-z]{2}-[a-z]+-\d_)[A-Za-z0-9]+/$1<pool-id>/g;
  s/(?<!\d)\d{12}(?!\d)/<account>/g;
'
