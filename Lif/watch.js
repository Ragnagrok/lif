// The page asks for itself every three seconds, unless somebody is in the middle of something.
history.replaceState(null, "", location.href.replace(/([?&])did=[^&]*&n=\d*/, "$1").replace(/[?&]$/, ""));
let changed = false;
addEventListener("input", () => { changed = true });
const busy = () => changed || document.hidden || document.querySelector("details[open], main button:hover, main summary:hover, main button:active") || !getSelection().isCollapsed || document.activeElement.matches(".find *");
async function again() {
  if (!busy()) try {
    const answer = await fetch(location.href, { cache: "no-store", redirect: "error" });
    if (!answer.ok) throw answer.status;
    const next = new DOMParser().parseFromString((await answer.text()).replace(/<style[^]*?<\/style>/, ""), "text/html"), at = document.activeElement.id;
    if (!busy()) for (const part of ["header", "main"]) document.querySelector(part).replaceWith(next.querySelector(part));
    if (at) document.getElementById(at)?.focus({ preventScroll: true });
    document.body.className = "";
  } catch { document.body.className = "stale"; document.querySelector("#clock span").textContent = "No answer since "; }
  setTimeout(again, 3000);
}
setTimeout(again, 3000);
