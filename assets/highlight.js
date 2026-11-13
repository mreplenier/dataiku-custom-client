// Syntax highlighting for the recipe editor.
//
// Small on purpose. A DSS recipe is one file in one of a handful of languages,
// and the job is to make its shape readable — where the strings end, which words
// are the language's and which are yours — not to parse it. Anything that would
// need a parser to get right is left alone rather than guessed at.
//
// The scanner runs on every keystroke, so it uses sticky regexes against the
// original string. Slicing the remainder at each step, which reads better, turns
// a long SQL recipe into quadratic work and makes the editor lag exactly where
// it matters.

const PYTHON_KEYWORDS = new Set([
  "and", "as", "assert", "async", "await", "break", "class", "continue", "def",
  "del", "elif", "else", "except", "finally", "for", "from", "global", "if",
  "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise",
  "return", "try", "while", "with", "yield", "True", "False", "None", "self",
  "print", "len", "range", "int", "str", "float", "list", "dict", "set",
]);

// Uppercase in the source, matched case-insensitively: SQL is written both ways
// and a recipe that shouts its keywords should not read differently from one
// that does not.
const SQL_KEYWORDS = new Set([
  "select", "from", "where", "group", "by", "order", "having", "join", "inner",
  "left", "right", "full", "outer", "cross", "on", "as", "and", "or", "not",
  "in", "exists", "between", "like", "ilike", "is", "null", "case", "when",
  "then", "else", "end", "union", "all", "distinct", "limit", "offset", "with",
  "insert", "into", "values", "update", "coalesce", "cast", "count", "sum",
  "avg", "min", "max", "over", "partition", "row_number", "rank", "asc", "desc",
  "create", "table", "view", "drop", "alter", "primary", "key", "using",
]);

// DSS's variable syntax. Also looked for inside strings and quoted names,
// where a SQL recipe usually puts it: '${date_arrete}'.
const VAR_RULE = /\$\{[^{}\n]*\}/y;
const VAR_INSIDE = /\$\{[^{}\n]*\}/g;

// JSON, for the variables panel: strings, numbers and three words.
const JSON_GRAMMAR = {
  keywords: new Set(["true", "false", "null"]),
  fold: false,
  rules: [
    ["string", /"(?:\\.|[^"\\\n])*("|$)/y],
    ["number", /-?\d+(\.\d+)?([eE][-+]?\d+)?/y],
    ["word", /[A-Za-z_]\w*/y],
  ],
};

// Sticky rules, tried in order at the current position. First match wins, which
// is why comments and strings come before anything that could match inside one.
const PYTHON = {
  keywords: PYTHON_KEYWORDS,
  fold: false,
  rules: [
    ["comment", /#[^\n]*/y],
    ["string", /([rbfu]{0,2})("""|''')[\s\S]*?(\2|$)/y],
    ["string", /([rbfu]{0,2})"(?:\\.|[^"\\\n])*("|$)/y],
    ["string", /([rbfu]{0,2})'(?:\\.|[^'\\\n])*('|$)/y],
    ["decorator", /@[A-Za-z_][\w.]*/y],
    ["number", /\d[\d_]*(\.\d+)?([eE][-+]?\d+)?/y],
    ["word", /[A-Za-z_]\w*/y],
  ],
};

const SQL = {
  keywords: SQL_KEYWORDS,
  // SQL is written in both cases; the keyword set is lowercase.
  fold: true,
  rules: [
    // A DSS variable, substituted before the query runs. First, so that one
    // standing where a table name goes is not read as a word and a brace.
    ["var", VAR_RULE],
    ["comment", /--[^\n]*/y],
    ["comment", /\/\*[\s\S]*?(\*\/|$)/y],
    // Doubled quotes are SQL's escape, hence the alternation rather than a
    // backslash rule: 'l''année' is one string, not two.
    ["string", /'(?:''|[^'\n])*('|$)/y],
    ["ident", /"(?:[^"\n])*("|$)/y],
    ["number", /\d[\d_]*(\.\d+)?/y],
    ["word", /[A-Za-z_]\w*/y],
  ],
};

// Recipe types whose payload is SQL. Matching on the name rather than on a fixed
// list, because DSS keeps growing SQL flavours — sql_query, sql_script,
// spark_sql_query, and whatever a plugin adds next — and they have all been
// named after it so far.
const SQL_TYPE = /sql|hive|impala/i;

// Anything else gets the Python-shaped grammar, which doubles as the fallback:
// # comments and quoted strings are worth having in R, shell and Scala even when
// their keywords do not light up.
//
// When the type says nothing — an unknown recipe type, or none at all — the code
// itself is asked. A file whose first real token is SELECT or WITH is SQL, and
// getting that right matters more than the rare Python recipe that opens with a
// query in a docstring.
const SQL_START = /^\s*(--[^\n]*\n|\/\*[\s\S]*?\*\/|\s)*(select|with|insert|update|delete|create)\b/i;

function grammarFor(recipeType, code) {
  if (recipeType === "json") return JSON_GRAMMAR;
  if (SQL_TYPE.test(recipeType || "")) return SQL;
  // Only the head is sniffed: the pattern has to skip leading comments, and
  // letting an alternation like that loose on a whole file is how a regex
  // becomes the slow part of an editor.
  if (!recipeType && SQL_START.test(code.slice(0, 400))) return SQL;
  return PYTHON;
}

// Above this, highlighting is dropped rather than run on every keystroke. A
// recipe this size is generated, not written, and a laggy editor would be a
// worse trade than plain text.
const MAX_CHARS = 120_000;

export function isHighlightable(code) {
  return typeof code === "string" && code.length <= MAX_CHARS;
}

// highlight returns HTML for one recipe's code: escaped text with <span>s around
// the tokens worth colouring.
//
// With `pairs`, brackets outside strings and comments are coloured by depth —
// three colours in turn, so that the one closing a call three levels down is
// told from its neighbours at a glance — and `caret`, a position in the text,
// marks the bracket beside it and its partner. A bracket with no partner is
// marked as such: an unclosed parenthesis is the error worth seeing before the
// database says it.
export function highlight(code, recipeType, { pairs = false, caret = null } = {}) {
  if (!isHighlightable(code)) return escapeHTML(code || "");
  const g = grammarFor(recipeType, code);
  const tokens = scan(code, g);
  const marks = pairs ? bracketMarks(code, tokens, caret) : null;

  let out = "";
  for (const t of tokens) {
    if (t.cls === "plain") {
      out += escapeHTML(t.text);
      continue;
    }
    if (t.cls === "bracket") {
      out += marks ? `<span class="${marks.get(t.start)}">${escapeHTML(t.text)}</span>` : escapeHTML(t.text);
      continue;
    }
    // A variable inside a string keeps the string's colour around it and gets
    // its own: it is the part of the literal that is not literal.
    const body = g === SQL && (t.cls === "string" || t.cls === "ident")
      ? escapeHTML(t.text).replace(VAR_INSIDE, (v) => `<span class="tok-var">${v}</span>`)
      : escapeHTML(t.text);
    out += `<span class="tok-${t.cls}">${body}</span>`;
  }

  // A text area's last empty line has height; a <pre> ending in a newline does
  // not render one. Without this the overlay drifts up by a line at the bottom
  // of the file.
  if (out.endsWith("\n") || out === "") out += " ";
  return out;
}

const OPEN = "([{";
const CLOSE = ")]}";

// scan cuts the code into tokens: runs of plain text, coloured tokens, and
// single brackets — which are only ever found in plain text, so a parenthesis
// in a string or a comment is never one.
function scan(code, g) {
  const tokens = [];
  let plainStart = -1;
  const flush = (end) => {
    if (plainStart >= 0) {
      tokens.push({ cls: "plain", text: code.slice(plainStart, end), start: plainStart });
      plainStart = -1;
    }
  };
  let i = 0;
  while (i < code.length) {
    let matched = false;
    for (const [kind, re] of g.rules) {
      re.lastIndex = i;
      const m = re.exec(code);
      if (!m || m.index !== i || m[0] === "") continue;
      const text = m[0];
      let cls = kind;
      if (kind === "word") {
        const word = g.fold ? text.toLowerCase() : text;
        if (g.keywords.has(word)) {
          cls = "keyword";
        } else if (code[i + text.length] === "(") {
          cls = "func";
        } else {
          // An ordinary name: no colour, and no span to pay for either.
          if (plainStart < 0) plainStart = i;
          i += text.length;
          matched = true;
          break;
        }
      }
      flush(i);
      tokens.push({ cls, text, start: i });
      i += text.length;
      matched = true;
      break;
    }
    if (matched) continue;
    const c = code[i];
    if (OPEN.includes(c) || CLOSE.includes(c)) {
      flush(i);
      tokens.push({ cls: "bracket", text: c, start: i });
    } else if (plainStart < 0) {
      plainStart = i;
    }
    i++;
  }
  flush(code.length);
  return tokens;
}

// bracketMarks gives every bracket its class: its depth's colour, unmatched
// when it has no partner, and the caret's pair on top.
function bracketMarks(code, tokens, caret) {
  const depthOf = new Map();
  const partner = new Map();
  const stack = [];
  for (const t of tokens) {
    if (t.cls !== "bracket") continue;
    if (OPEN.includes(t.text)) {
      depthOf.set(t.start, stack.length);
      stack.push(t);
      continue;
    }
    const top = stack[stack.length - 1];
    if (top && OPEN.indexOf(top.text) === CLOSE.indexOf(t.text)) {
      stack.pop();
      depthOf.set(t.start, stack.length);
      partner.set(t.start, top.start);
      partner.set(top.start, t.start);
    } else {
      depthOf.set(t.start, -1);
    }
  }
  for (const t of stack) depthOf.set(t.start, -1);

  // The bracket just before the caret first, as editors do: it is the one
  // just typed.
  let lit = null;
  if (caret !== null) {
    for (const at of [caret - 1, caret]) {
      if (depthOf.has(at)) {
        lit = at;
        break;
      }
    }
  }
  const litPair = lit !== null && partner.has(lit) ? partner.get(lit) : null;
  const marks = new Map();
  for (const [at, depth] of depthOf) {
    let cls = depth < 0 ? "tok-unpaired" : `tok-b${depth % 3}`;
    if (at === lit || at === litPair) cls += " tok-match";
    marks.set(at, cls);
  }
  return marks;
}

function escapeHTML(s) {
  return String(s).replace(/[&<>]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;" }[c]));
}
