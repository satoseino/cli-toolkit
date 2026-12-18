---
title: Golden <document>
url: https://example.com/a?b=1&c=2
tags: [one, two]
nested:
  key: value
notes: |
  line one
  line two
---

# Golden `document` & friends

A paragraph with *emphasis*, **strong**, ~~strikethrough~~ and a bare URL: https://example.com/bare.

## Links

- [relative](./other.md#section)
- [spaces](<./with spaces.md> "A title")
- [external](https://example.com/page.md)
- [reference][ref] and <https://example.com/auto.md>
- ![image](./image.md)

[ref]: ../up/reference.md

## Table

| Name | Count |
|:-----|------:|
| a    | 1     |
| b \| c | 2   |

## Code

```go
func main() { fmt.Println("<&>") }
```

- [x] done
- [ ] open

<div onclick="alert(1)">raw HTML stays omitted</div>

Template syntax is inert: {{.}}
