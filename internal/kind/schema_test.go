package kind

import (
	"testing"
	"time"
)

type sampleSettings struct {
	Listen  string        `json:"listen" format:"hostport" default:":8080"`
	Timeout time.Duration `json:"timeout" default:"5"`
	Token   string        `json:"token" secret:"true"`
}

func (sampleSettings) Describe() map[string]FieldDesc {
	return map[string]FieldDesc{
		"listen":  {Label: "Listen address"},
		"timeout": {Label: "Timeout"},
		"token":   {Label: "Token"},
	}
}

func TestSchemaOfInfersTypesAndDescribe(t *testing.T) {
	schema, err := SchemaOf(sampleSettings{}, sampleSettings{}.Describe())
	if err != nil {
		t.Fatal(err)
	}
	if len(schema) != 3 {
		t.Fatalf("fields = %#v", schema)
	}
	if schema[0].Type != "string" || schema[0].Format != "hostport" || schema[0].Label != "Listen address" {
		t.Fatalf("listen = %#v", schema[0])
	}
	if schema[1].Type != "duration" {
		t.Fatalf("timeout = %#v", schema[1])
	}
	if !schema[2].Secret {
		t.Fatalf("token = %#v", schema[2])
	}
}

func TestValidateStructRequiredAndFormat(t *testing.T) {
	errs := ValidateStruct(&sampleSettings{Listen: "not-a-listen"}, "settings")
	if len(errs) == 0 {
		t.Fatal("expected hostport error")
	}
}

func TestMergeAndRedactSecrets(t *testing.T) {
	schema, err := SchemaOf(sampleSettings{}, sampleSettings{}.Describe())
	if err != nil {
		t.Fatal(err)
	}
	redacted := RedactSecrets(schema, map[string]any{"token": "abc"})
	status, _ := redacted["token"].(map[string]any)
	if status["set"] != true {
		t.Fatalf("redacted = %#v", redacted)
	}
	kept := MergeSecrets(schema, map[string]any{"token": "abc"}, map[string]any{})
	if kept["token"] != "abc" {
		t.Fatalf("omitted secret = %#v", kept)
	}
	cleared := MergeSecrets(schema, map[string]any{"token": "abc"}, map[string]any{"token": ""})
	if _, ok := cleared["token"]; ok {
		t.Fatalf("cleared secret = %#v", cleared)
	}
}

func TestCompletenessErrors(t *testing.T) {
	errs := CompletenessErrors("sample", sampleSettings{}, map[string]FieldDesc{
		"listen": {Label: "Listen address"},
		"nope":   {Label: "Nope"},
	})
	if len(errs) < 2 {
		t.Fatalf("completeness = %#v", errs)
	}
}
