package catalog

import "fmt"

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

// UnmarshalText reads a unit in customizations.json.
func (u *Unit) UnmarshalText(b []byte) error {
	switch string(b) {
	case "rupees":
		*u = Rupees
	case "paise":
		*u = Paise
	default:
		return fmt.Errorf("money unit %q is not rupees or paise", b)
	}
	return nil
}

// Most billing fields are rupees, but top-ups and gateway payments answer in
// paise under the same names. A wrong guess shows an amount 100 times too
// large, so units are listed, never inferred: a field that is not here prints
// as the plain number the API sent. A field whose unit differs in one command is
// listed in that module's customizations.json.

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

// Money returns the unit of a response field.
func (t *Tool) Money(field string) Unit {
	if u, ok := t.custom.Money[field]; ok {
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
