// The one that is being read is marked in the list, and what is to be copied is.
addEventListener("click", async e => {
  const button = e.target.closest("figure button");
  if (!button) return;
  const pre = button.closest("figure").querySelector("pre");
  try { await navigator.clipboard.writeText(pre.textContent); button.textContent = "Copied"; }
  catch { getSelection().selectAllChildren(pre); button.textContent = "Selected"; }
  setTimeout(() => { button.textContent = "Copy" }, 1500);
});
const list = document.querySelector("nav details"), narrow = matchMedia("(max-width: 900px)");
const fold = () => { list.open = !narrow.matches };
fold(); narrow.addEventListener("change", fold);
list.addEventListener("click", e => { if (narrow.matches && e.target.closest("a")) list.open = false });
const links = new Map([...list.querySelectorAll("a")].map(a => [a.hash.slice(1), a]));
const reading = new IntersectionObserver(seen => {
  for (const s of seen) if (s.isIntersecting) {
    for (const a of links.values()) a.removeAttribute("aria-current");
    links.get(s.target.id)?.setAttribute("aria-current", "true");
  }
}, { rootMargin: "-20% 0px -75% 0px" });
for (const a of document.querySelectorAll("article")) reading.observe(a);
