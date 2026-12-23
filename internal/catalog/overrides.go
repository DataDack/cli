package catalog

import "regexp"

// Everything the CLI knows that the catalogue does not say. Keep it here, not
// in the command code: one place to review when a group is switched on.

// enabledGroups are the groups that become commands. To switch one on, add it
// here and run the tests: they fail until its paid commands are reviewed, its
// names are locked and its wording is fit for a customer.
var enabledGroups = []string{
	"compute", "networking", "firewall", "storage", "billing", "account", "catalog",
}

// renamedCommands: catalogue tool name -> command name.
var renamedCommands = map[string]string{
	"list-promo-credits":          "list-promo-grants",
	"list-wallet-funding-credits": "list-wallet-funding-receipts",
}

// renamedInputs: tool -> input -> flag name.
var renamedInputs = map[string]map[string]string{
	"start-wallet-top-up": {"credits": "amount"},
}

const billingCycleHelp = "hourly: metered and charged to the wallet each hour (default). monthly: the month is charged upfront."

// inputHelp replaces an input's description.
var inputHelp = map[string]map[string]string{
	"start-wallet-top-up": {"credits": "Amount to add to the wallet in whole ₹, before GST (minimum 100)."},
	"allocate-static-ip":  {"billing_cycle": billingCycleHelp},
	"create-disk":         {"billing_cycle": billingCycleHelp},
}

// descriptions replaces a tool's description where the catalogue's wording is
// written for an AI model or counts money in "credits". Amounts are ₹.
var descriptions = map[string]string{
	"redeem-promo-code":               "Redeem a promo code (3-32 characters) for the active account. Its value is added to the wallet as granted balance. Preview it first with preview-promo-code.",
	"list-promo-credits":              "What the active account was granted (promo codes, welcome credit, referral payouts), newest first, with amount, remaining and expiry in ₹.",
	"get-promo-wallet":                "The active account's wallet balance split into money paid in and money granted (promo codes, welcome credit, referrals), in ₹.",
	"list-ledger-entries":             "Every movement on an account's wallet ledger (top-ups, charges, grants, refunds, adjustments) with a running balance, in ₹.",
	"list-wallet-funding-credits":     "Each amount added to the wallet (payment, grant, bonus) and how much of it is spent, refunded, expired or left, in ₹.",
	"list-wallet-funding-by-resource": "What each resource's charges drew from paid money and from granted balance, in ₹.",
	"start-wallet-top-up":             "Start a wallet top-up. Returns a payment link that includes GST; nothing is charged until it is paid in a browser.",
	"verify-wallet-top-up":            "Check a wallet top-up with the payment gateway and settle it if it was paid.",
	"get-wallet-balance":              "Get the current account's wallet balance in ₹.",
	"list-wallet-top-ups":             "List the active account's wallet top-ups with amount, GST, total, status and when paid. A pending one can be settled with verify-wallet-top-up.",
	"get-wallet-top-up":               "Get one wallet top-up with amount, tax, status and gateway references. Get the id from list-wallet-top-ups.",
	"list-statements":                 "List the active account's monthly wallet statements: what was added and what was charged each month, in ₹.",
	"get-usage-report":                "Your own usage charges for one month, in ₹.",
}

// paid are the commands that charge the wallet or start a recurring charge.
// They ask before running.
var paid = map[string]string{
	"create-vm":                "Launching this VM charges your wallet.",
	"resize-vm":                "Billing moves to the new size's price.",
	"change-vm-billing-cycle":  "Switching to monthly charges the wallet upfront; switching to hourly starts hourly charges.",
	"assign-vm-public-ip":      "A static public IP is charged to your wallet. A dynamic one is free.",
	"set-vm-public-ip-type":    "A static public IP is charged to your wallet. A dynamic one is free.",
	"allocate-static-ip":       "A static IP is charged to your wallet until you release it.",
	"create-network-interface": "This may charge your wallet.",
	"create-nat-gateway":       "A NAT gateway is charged to your wallet until you delete it.",
	"create-snapshot":          "Snapshots are charged hourly on the size of the disks they cover.",
	"create-snapshot-schedule": "Every snapshot this schedule takes is charged hourly.",
	"create-disk":              "The disk is charged to your wallet until you delete it.",
	"clone-disk":               "The clone is charged as a new disk.",
	"resize-disk":              "Billing moves to the new disk size now.",
}

// notPaid are commands whose description mentions money but which charge
// nothing by themselves. Reviewed by hand; the guard test needs every
// money-mentioning write to be in paid or here.
var notPaid = map[string]string{
	"delete-vm":           "ends billing",
	"delete-disk":         "ends billing",
	"detach-disk":         "billing unchanged",
	"release-static-ip":   "ends billing",
	"unassign-static-ip":  "billing unchanged",
	"delete-nat-gateway":  "ends billing",
	"redeem-promo-code":   "adds money",
	"start-wallet-top-up": "only creates a payment link",
}

// moneyWords finds a description that talks about charging.
var moneyWords = regexp.MustCompile(`(?i)costs money|wallet|\bcharge[sd]?\b|\bbilled\b|\bbilling (moves|ends|starts)\b|₹`)

// alsoDestructive are commands the catalogue does not mark destructive but
// that cannot be undone from the CLI.
var alsoDestructive = map[string]bool{
	// Hands the account to another owner.
	"confirm-account-transfer": true,
}

// secretInputs are never accepted as a flag value: a flag lands in the shell
// history and in the process list. They are read from stdin or a hidden
// prompt.
var secretInputs = map[string]bool{
	"admin_password": true, "password": true, "shared_secret": true, "private_key": true,
	"secret_access_key": true, "secrets": true, "otp": true,
}

// waitFor names the status a command settles in, where "not in transition"
// is not enough (a stopped VM is settled both before and after a start).
var waitFor = map[string]func(args map[string]any) string{
	"vm-power": func(a map[string]any) string {
		if a["action"] == "stop" {
			return "stopped"
		}
		return "running"
	},
}

// idempotentPrefixes are the routes whose module mounts the server's
// Idempotency middleware (compute_manager: middleware.Idempotency in each
// apps/vpc/*_module.go). It covers POST and PUT only. A write anywhere else is
// never retried automatically, because the server would run it twice.
var idempotentPrefixes = []string{
	"/api/v1/vpc/ippool", "/api/v1/vpc/ipsets", "/api/v1/vpc/nacls", "/api/v1/vpc/natgateway",
	"/api/v1/vpc/networkinterfaces", "/api/v1/vpc/networks", "/api/v1/vpc/peerings",
	"/api/v1/vpc/routers", "/api/v1/vpc/securitygroups", "/api/v1/vpc/staticips",
	"/api/v1/vpc/subnets", "/api/v1/vpc/vpn",
}
