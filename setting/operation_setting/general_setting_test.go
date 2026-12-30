package operation_setting

import "testing"

func TestQuotaDisplayTypeDefaultsToCNY(t *testing.T) {
	original := GetGeneralSetting().QuotaDisplayType
	t.Cleanup(func() { GetGeneralSetting().QuotaDisplayType = original })

	for _, value := range []string{"", "USD", "CUSTOM", "unknown"} {
		GetGeneralSetting().QuotaDisplayType = value
		if got := GetQuotaDisplayType(); got != QuotaDisplayTypeCNY {
			t.Fatalf("quota display type %q normalized to %q, want CNY", value, got)
		}
		if !IsCNYDisplay() || !IsCurrencyDisplay() {
			t.Fatalf("quota display type %q must display CNY", value)
		}
		if got := GetCurrencySymbol(); got != "¥" {
			t.Fatalf("currency symbol %q, want ¥", got)
		}
	}

	GetGeneralSetting().QuotaDisplayType = QuotaDisplayTypeTokens
	if IsCurrencyDisplay() || GetQuotaDisplayType() != QuotaDisplayTypeTokens {
		t.Fatal("TOKENS display mode must remain available as a token usage view")
	}
	if got := GetCurrencySymbol(); got != "" {
		t.Fatalf("TOKENS currency symbol = %q, want empty", got)
	}
}

func TestValidateQuotaDisplayTypeRejectsRetiredCurrencies(t *testing.T) {
	for _, value := range []string{QuotaDisplayTypeCNY, QuotaDisplayTypeTokens} {
		if err := ValidateQuotaDisplayType(value); err != nil {
			t.Fatalf("ValidateQuotaDisplayType(%q) = %v", value, err)
		}
	}
	for _, value := range []string{"", "USD", "CUSTOM", "EUR"} {
		if err := ValidateQuotaDisplayType(value); err == nil {
			t.Fatalf("ValidateQuotaDisplayType(%q) succeeded, want error", value)
		}
	}
}
