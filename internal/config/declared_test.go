package config

import "testing"

func TestDeclaredVariablesRoundTripAndRefuseAMalformedLine(t *testing.T) {
	got, err := ParseDeclared("# env\nsnowflake_env = DEV\n\nb=x=y\n")
	if err != nil || got["snowflake_env"] != "DEV" || got["b"] != "x=y" || len(got) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	if DeclaredText(got) != "b = x=y\nsnowflake_env = DEV\n" {
		t.Fatalf("text = %q", DeclaredText(got))
	}
	if _, err := ParseDeclared("ok = 1\njust text"); err == nil || err.Error() != "ligne 2 : « nom = valeur » attendu" {
		t.Fatalf("err = %v", err)
	}
}
