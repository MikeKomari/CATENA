import type { Block } from "@/lib/integration";
import { CopyButton } from "./CopyButton";
import { Inline } from "./Inline";

export function GuideBlocks({ blocks }: { blocks: Block[] }) {
  return (
    <>
      {blocks.map((b, i) => {
        switch (b.kind) {
          case "p":
            return <p key={i}><Inline text={b.text} /></p>;
          case "list":
            return (
              <ul key={i}>
                {b.items.map((item) => <li key={item}><Inline text={item} /></li>)}
              </ul>
            );
          case "code":
            return (
              <figure key={i} className="snippet">
                {b.file && <figcaption><code>{b.file}</code></figcaption>}
                <div className="tabpanel">
                  <pre className="code"><code>{b.code}</code></pre>
                  <CopyButton text={b.code} className="copy" />
                </div>
              </figure>
            );
          case "table":
            return (
              <div key={i} className="table-wrap">
                <table>
                  <thead><tr>{b.head.map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
                  <tbody>
                    {b.rows.map((r) => (
                      <tr key={r.join("|")}>{r.map((c, j) => <td key={j}><Inline text={c} /></td>)}</tr>
                    ))}
                  </tbody>
                </table>
              </div>
            );
        }
      })}
    </>
  );
}
