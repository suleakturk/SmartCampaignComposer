package segment

import (
	"fmt"
	"strings"
)

// Explain renders a segment as a Turkish sentence for the UI. It is built
// from the AST alone — no LLM — so the text always describes exactly what
// the compiler will run. n must be valid (see Validate). cityNames maps city codes to display names; a code
// without an entry is shown as is.
func Explain(n Node, cityNames map[string]string) string {
	return "Kitle: " + explainNode(n, cityNames, true)
}

func explainNode(n Node, names map[string]string, root bool) string {
	if n.IsGroup() {
		parts := make([]string, len(n.Children))
		for i, c := range n.Children {
			parts[i] = explainNode(c, names, false)
		}
		if len(parts) == 1 {
			return parts[0]
		}
		sep := " ve "
		if n.Op == OpOr {
			sep = " veya "
		}
		s := strings.Join(parts, sep)
		if root {
			return s
		}
		return "(" + s + ")"
	}

	switch n.Field {
	case FieldCity:
		return "şehir: " + listPhrase(n, func(v string) string {
			if name, ok := names[v]; ok {
				return name
			}
			return v
		})
	case FieldLanguage:
		return "dil: " + listPhrase(n, languageName)
	}

	var what [2]string // performed, not performed
	switch n.Field {
	case FieldCartAdd:
		what = [2]string{"sepete ürün eklemiş", "sepete ürün eklememiş"}
	case FieldPurchase:
		what = [2]string{"satın alma yapmış", "satın alma yapmamış"}
	case FieldPageView:
		what = [2]string{"sayfa görüntülemiş", "sayfa görüntülememiş"}
	}
	phrase := what[0]
	if n.Op == OpNotPerformed {
		phrase = what[1]
	}
	return fmt.Sprintf("son %d günde %s", *n.WithinDays, phrase)
}

func listPhrase(n Node, label func(string) string) string {
	labels := make([]string, len(n.Values))
	for i, v := range n.Values {
		labels[i] = label(v)
	}
	s := strings.Join(labels, " veya ")
	if n.Op == OpNotIn {
		return s + " dışında"
	}
	return s
}

func languageName(code string) string {
	switch code {
	case "tr":
		return "Türkçe"
	case "en":
		return "İngilizce"
	default:
		return strings.ToUpper(code)
	}
}
