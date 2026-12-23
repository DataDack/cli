package catalog

// Unit is what a money field counts.
type Unit int

const (
	// NotMoney is any other field.
	NotMoney Unit = iota
	// Rupees is a ₹ amount.
	Rupees
	// Paise is a hundredth of ₹.
	Paise
)

// Most billing fields are rupees, but top-ups and gateway payments answer in
// paise under the same names. A wrong guess shows an amount 100 times too
// large, so units are listed, never inferred: a field that is not here prints
// as the plain number the API sent.

var rupeeFields = map[string]bool{
	"balance": true, "balance_after": true, "locked_credit": true, "opening_balance": true, "closing_balance": true,
	"credits": true, "credits_added": true, "credits_used": true, "usage_credits": true, "bonus_credits": true,
	"monthly_amount": true, "hourly_rate": true, "list_amount": true, "unit_price": true, "cost": true,
	"charged": true, "granted": true, "unattributed": true, "unfunded": true, "returned": true,
	"spent": true, "refunded": true, "expired": true, "expired_amount": true, "remaining": true,
	"gross_subtotal": true, "discount_amount": true, "subtotal": true,
	"price_hourly": true, "price_monthly": true, "price_yearly": true, "price_spot_hourly": true,
	"price_reserved_monthly": true, "price_reserved_yearly": true, "price_idle_hourly": true, "price_per_gb": true,
	"price_per_gb_month": true, "price_per_gb_hour": true, "price_per_iops": true, "price_per_throughput_mbps": true,
	"snapshot_price_per_gb_month": true, "price_gateway_hourly": true, "price_gateway_monthly": true,
	"price_user_hourly": true, "user_monthly_cap": true, "price_per_capacity_unit_hour": true,
}

// toolMoney are fields whose name means money only in these tools, or whose
// unit differs there.
var toolMoney = map[string]map[string]Unit{
	"estimate-vm-cost":            {"list_price": Rupees, "base": Rupees, "gst": Rupees, "total": Rupees, "due_now": Rupees},
	"list-wallet-funding-credits": {"amount": Rupees},
	"list-ledger-entries":         {"amount": Rupees},
	"get-welcome-credit":          {"amount": Rupees},
	"start-wallet-top-up":         topUp,
	"verify-wallet-top-up":        topUp,
	"list-wallet-top-ups":         topUp,
	"get-wallet-top-up":           topUp,
	"list-payments":               {"amount": Paise},
}

var topUp = map[string]Unit{"base_amount": Paise, "gst_amount": Paise, "total_amount": Paise, "amount": Paise}

// Money returns the unit of a response field.
func (t *Tool) Money(field string) Unit {
	if u, ok := toolMoney[t.Name][field]; ok {
		return u
	}
	if (t.Group == "billing" || t.Group == "catalog") && rupeeFields[field] {
		return Rupees
	}
	return NotMoney
}

// labels are table headings for fields the API counts in "credits" (₹1 each).
var labels = map[string]string{
	"credits": "wallet_value", "credits_added": "added", "credits_used": "used", "usage_credits": "usage",
	"bonus_credits": "bonus", "locked_credit": "locked_until_kyc", "credit_entry_id": "ledger_entry_id",
}

// Label is a field's table heading. JSON output keeps the API's names.
func Label(field string) string {
	if l := labels[field]; l != "" {
		return l
	}
	return field
}
