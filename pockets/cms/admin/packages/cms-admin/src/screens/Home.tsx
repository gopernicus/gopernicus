import { ScreenTitle, useAdmin } from "../context.tsx";
import { useRouter } from "../router.tsx";
import { routePath } from "../routes.ts";

/** The admin's home: every content type, with its list and a new entry. */
export function Home() {
  const { schema } = useAdmin();
  const { href } = useRouter();
  const types = schema.types.filter((t) => !t.singleton);
  return (
    <>
      <ScreenTitle>Content</ScreenTitle>
      {types.length === 0 && <p>The server has no content types.</p>}
      <ul className="gp-admin__cards">
        {types.map((t) => (
          <li key={t.slug} className="gp-admin__card">
            <h2><a href={href(routePath({ name: "list", type: t.slug }))}>{t.plural || t.slug}</a></h2>
            <a href={href(routePath({ name: "new", type: t.slug }))} className="gp-button">New {(t.singular || t.slug).toLowerCase()}</a>
          </li>
        ))}
      </ul>
    </>
  );
}
