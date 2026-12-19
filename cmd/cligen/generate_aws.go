package main

import (
	"fmt"
	"io"
	pathpkg "path"
	"strings"
)

// awsImports are the packages the AWS resolvers use, besides context, errors and cli.
var awsImports = []string{
	"fmt",
	"io",
	"strings",
	"sync",
	"github.com/aws/aws-sdk-go-v2/aws",
	"github.com/aws/aws-sdk-go-v2/aws/transport/http",
	"github.com/aws/aws-sdk-go-v2/config",
	"github.com/aws/aws-sdk-go-v2/service/s3",
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager",
	"github.com/aws/aws-sdk-go-v2/service/ssm",
}

// awsImportName is the usual name of an AWS resolver import, its $name placeholder in the
// generated code.
func awsImportName(path string) string {
	if path == "github.com/aws/aws-sdk-go-v2/aws/transport/http" {
		return "awshttp"
	}
	return pathpkg.Base(path)
}

// awsNames replaces the $name placeholders of the AWS resolver code with the names the
// generated file imports the packages under.
func (gen *Generator) awsNames() *strings.Replacer {
	pairs := []string{}
	for _, path := range awsImports {
		name := awsImportName(path)
		pairs = append(pairs, "$"+name+".", gen.qualify(path, name)+".")
	}

	return strings.NewReplacer(pairs...)
}

func (gen *Generator) generateAWSResolvers(out io.Writer) {
	w := &strings.Builder{}
	defer func() { fmt.Fprint(out, gen.awsNames().Replace(w.String())) }()

	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "// cligenAWSConfigCache holds the AWS configuration once it has loaded.")
	fmt.Fprintln(w, "var cligenAWSConfigCache struct {")
	fmt.Fprintln(w, "$sync.Mutex")
	fmt.Fprintln(w, "cfg *$aws.Config")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "// cligenAWSConfig loads the AWS configuration on first use, with the context of the caller so")
	fmt.Fprintln(w, "// that it can be canceled. A failed load is not cached.")
	fmt.Fprintln(w, "func cligenAWSConfig(ctx context.Context) ($aws.Config, error) {")
	fmt.Fprintln(w, "cligenAWSConfigCache.Lock()")
	fmt.Fprintln(w, "defer cligenAWSConfigCache.Unlock()")
	fmt.Fprintln(w, "if cligenAWSConfigCache.cfg == nil {")
	fmt.Fprintln(w, "cfg, err := $config.LoadDefaultConfig(ctx)")
	fmt.Fprintln(w, "if err != nil {")
	fmt.Fprintln(w, "return $aws.Config{}, err")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "cligenAWSConfigCache.cfg = &cfg")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "return *cligenAWSConfigCache.cfg, nil")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "func resolveNativeValue(ctx context.Context, arg *cli.Arg, value string) (string, bool, error) {")
	fmt.Fprintln(w, "// @@aws: is a literal @aws:, which an at-file arg unescapes itself.")
	fmt.Fprintln(w, `if literal, ok := $strings.CutPrefix(value, "@"); ok && $strings.HasPrefix(literal, "@aws:") {`)
	fmt.Fprintln(w, "if arg.AtFile {")
	fmt.Fprintln(w, "return value, false, nil")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "return literal, true, cli.ErrTyped")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, `rest, ok := $strings.CutPrefix(value, "@aws:")`)
	fmt.Fprintln(w, "if !ok {")
	fmt.Fprintln(w, "return value, false, nil")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, `kind, name, ok := $strings.Cut(rest, ":")`)
	fmt.Fprintln(w, `if !ok || name == "" {`)
	fmt.Fprintf(w, "%s\n", `return "", true, cli.InvalidValue($fmt.Errorf("invalid AWS native value %q", value))`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "cfg, err := cligenAWSConfig(ctx)")
	fmt.Fprintln(w, "if err != nil {")
	fmt.Fprintf(w, "%s\n", `return "", true, $fmt.Errorf("load AWS config: %w", err)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "switch kind {")
	fmt.Fprintln(w, `case "ssm":`)
	fmt.Fprintln(w, "resp, err := $ssm.NewFromConfig(cfg).GetParameter(ctx, &$ssm.GetParameterInput{")
	fmt.Fprintln(w, "Name:           $aws.String(name),")
	fmt.Fprintln(w, "WithDecryption: $aws.Bool(true),")
	fmt.Fprintln(w, "})")
	fmt.Fprintln(w, "if err != nil {")
	fmt.Fprintf(w, "%s\n", `return "", true, $fmt.Errorf("resolve %q: %w", value, err)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "if resp.Parameter == nil || resp.Parameter.Value == nil {")
	fmt.Fprintf(w, "%s\n", `return "", true, $fmt.Errorf("resolve %q: empty parameter value", value)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "return *resp.Parameter.Value, true, nil")
	fmt.Fprintln(w, `case "secret":`)
	fmt.Fprintln(w, "resp, err := $secretsmanager.NewFromConfig(cfg).GetSecretValue(ctx, &$secretsmanager.GetSecretValueInput{")
	fmt.Fprintln(w, "SecretId: $aws.String(name),")
	fmt.Fprintln(w, "})")
	fmt.Fprintln(w, "if err != nil {")
	fmt.Fprintf(w, "%s\n", `return "", true, $fmt.Errorf("resolve %q: %w", value, err)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "if resp.SecretString == nil {")
	fmt.Fprintf(w, "%s\n", `return "", true, $fmt.Errorf("resolve %q: secret string is empty", value)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "return *resp.SecretString, true, nil")
	fmt.Fprintln(w, "default:")
	fmt.Fprintf(w, "%s\n", `return "", true, cli.InvalidValue($fmt.Errorf("unsupported AWS native value %q", value))`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "func resolveNativeReader(ctx context.Context, arg *cli.Arg, value string) ($io.Reader, bool, error) {")
	fmt.Fprintln(w, "// The key is taken as written: it may hold #, ? or %, which a URL would not keep.")
	fmt.Fprintln(w, `if len(value) < 5 || !$strings.EqualFold(value[:5], "s3://") {`)
	fmt.Fprintln(w, "return nil, false, nil")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, `bucket, key, _ := $strings.Cut(value[5:], "/")`)
	fmt.Fprintln(w, `if bucket == "" || key == "" {`)
	fmt.Fprintf(w, "%s\n", `return nil, true, cli.InvalidValue($fmt.Errorf("invalid S3 URI %q", value))`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "cfg, err := cligenAWSConfig(ctx)")
	fmt.Fprintln(w, "if err != nil {")
	fmt.Fprintf(w, "%s\n", `return nil, true, $fmt.Errorf("load AWS config: %w", err)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "// Without usable credentials, read public objects anonymously. If that fails too, report")
	fmt.Fprintln(w, "// why the credentials were unusable, such as an expired SSO token.")
	fmt.Fprintln(w, "var credErr error")
	fmt.Fprintln(w, "anonymous := cfg.Credentials == nil")
	fmt.Fprintln(w, "if !anonymous {")
	fmt.Fprintln(w, "if _, err := cfg.Credentials.Retrieve(ctx); err != nil {")
	fmt.Fprintln(w, "anonymous, credErr = true, err")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "getObject := func(anonymous bool) (*$s3.GetObjectOutput, error) {")
	fmt.Fprintln(w, "return $s3.NewFromConfig(cfg, func(o *$s3.Options) {")
	fmt.Fprintln(w, "o.DisableLogOutputChecksumValidationSkipped = true")
	fmt.Fprintln(w, "if anonymous {")
	fmt.Fprintln(w, "o.Credentials = $aws.AnonymousCredentials{}")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "}).GetObject(ctx, &$s3.GetObjectInput{")
	fmt.Fprintln(w, "Bucket: $aws.String(bucket),")
	fmt.Fprintln(w, "Key: $aws.String(key),")
	fmt.Fprintln(w, "})")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "resp, err := getObject(anonymous)")
	fmt.Fprintln(w, "if err != nil && credErr != nil {")
	fmt.Fprintf(w, "%s\n", `return nil, true, $fmt.Errorf("resolve %q anonymously, as AWS credentials are unavailable (%v): %w", value, credErr, err)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "// Credentials that are valid but denied, for example in another account, may still")
	fmt.Fprintln(w, "// read a public object anonymously. If that fails too, report the signed error.")
	fmt.Fprintln(w, "var respErr *$awshttp.ResponseError")
	fmt.Fprintln(w, "if err != nil && !anonymous && errors.As(err, &respErr) && respErr.HTTPStatusCode() == 403 {")
	fmt.Fprintln(w, "if anonResp, anonErr := getObject(true); anonErr == nil {")
	fmt.Fprintln(w, "resp, err = anonResp, nil")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "if err != nil {")
	fmt.Fprintf(w, "%s\n", `return nil, true, $fmt.Errorf("resolve %q: %w", value, err)`)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w, "return resp.Body, true, nil")
	fmt.Fprintln(w, "}")
}
