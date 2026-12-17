import { ScreenTitle } from "../context.tsx";
import { useRouter } from "../router.tsx";

export function NotFound() {
  const { href } = useRouter();
  return (
    <>
      <ScreenTitle>Not found</ScreenTitle>
      <p>There is nothing at this address.</p>
      <p><a href={href("/")}>Go to the admin's home</a></p>
    </>
  );
}
