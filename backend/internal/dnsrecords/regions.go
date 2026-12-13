package dnsrecords

// Region data from the "Email receiving endpoints" and "DKIM domains" tables at
// https://docs.aws.amazon.com/general/latest/gr/ses.html (checked December 2026).
// Update both lists when AWS adds regions.

const defaultDKIMDomain = "dkim.amazonses.com"

// supportsReceiving reports whether SES has an inbound SMTP endpoint in region.
func supportsReceiving(region string) bool {
	switch region {
	case "us-east-1", "us-east-2", "us-west-1", "us-west-2",
		"af-south-1",
		"ap-south-1", "ap-northeast-1", "ap-northeast-2", "ap-northeast-3",
		"ap-southeast-1", "ap-southeast-2", "ap-southeast-3",
		"ca-central-1",
		"eu-central-1", "eu-west-1", "eu-west-2", "eu-west-3", "eu-south-1", "eu-north-1",
		"il-central-1", "me-south-1", "sa-east-1":
		return true
	default:
		return false
	}
}

// dkimDomain returns the Easy DKIM CNAME target domain for region. Most
// regions share dkim.amazonses.com; newer ones use a regional domain.
func dkimDomain(region string) string {
	switch region {
	case "af-south-1", "ap-south-2", "ap-southeast-3", "ap-southeast-4",
		"ap-southeast-5", "ap-southeast-6", "ap-southeast-7", "ap-northeast-3",
		"ap-east-2", "ca-west-1", "eu-south-1", "eu-south-2", "eu-central-2",
		"il-central-1", "mx-central-1", "me-central-1", "us-gov-east-1":
		return "dkim." + region + ".amazonses.com"
	default:
		return defaultDKIMDomain
	}
}
