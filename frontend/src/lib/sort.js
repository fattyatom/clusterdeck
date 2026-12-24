// A column that can be sorted is { title, by }, where by reads a row's value; a
// plain title cannot. The address names the column, with a "-" for descending.
const slug = (column) => column.title.toLowerCase().replaceAll(" ", "-");

export function readSort(head, value) {
  const desc = !!value?.startsWith("-");
  const name = desc ? value.slice(1) : value;
  const column = head.find((c) => c.by && slug(c) === name);
  return column ? { column, desc } : null;
}

// nextSort is what a click on a column asks for: up, down, then the server's order again.
export function nextSort(column, sort) {
  if (sort?.column !== column) return slug(column);
  return sort.desc ? "" : `-${slug(column)}`;
}

const missing = (v) => v === undefined || v === null || v === "";

// sortRows puts rows without a value last in both directions.
export function sortRows(rows, sort) {
  if (!sort) return rows;
  const { column: { by }, desc } = sort;
  return [...rows].sort((x, y) => {
    const [a, b] = [by(x), by(y)];
    if (missing(a) || missing(b)) return missing(a) - missing(b);
    const order = typeof a === "number" ? a - b : String(a).localeCompare(String(b), "en", { numeric: true });
    return desc ? -order : order;
  });
}

const TONES = ["bad", "warn", "info", "good"];

// severity sorts a status by its tone, trouble first.
export function severity(status) {
  if (!status) return undefined;
  const at = TONES.indexOf(status.tone);
  return at < 0 ? TONES.length : at;
}
