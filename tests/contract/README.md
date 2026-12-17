# Contract Tests

These tests verify that every SDK implements identical observable behaviour
against the shared protocol vectors and fixtures.

Structure:

```
tests/contract/
├── go.mod / go.sum               (Go contract test module with replace to packages/sdk-go)
├── hmac/test-{python,js,rust,php,go}
├── scheduler/test-{python,js,rust,php,go}
├── retry/test-{python,js,rust,php,go}
├── errors/test-{python,js,rust,php,go}
├── config/test-{python,js,rust,php,go}
└── response/test-{python,js,rust,php,go}
```

All files read directly from:

- `packages/protocol/test-vectors/*.json`
- `tests/fixtures/config/` and `expected.json`

Never copy vector data into language-specific files.

Run everything available locally with `bash scripts/test-all.sh`.

PHP: PHPUnit maps file names to class names, so the canonical `tests/contract/*/test-php.php` classes are discovered through thin wrappers in `packages/sdk-php/tests/Contract/*Test.php` (which require the canonical files).
