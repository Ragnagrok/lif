// Who tries the portal in a browser, for the files beside this one: each is
//   require('./people.cjs')(({ trial, buy }) => [trial('what it is', async person => { ... }), ...]);
// and is run as node tries/FILE.cjs http://localhost:PORT [DIRECTORY FOR PICTURES]. ONLY=text
// does those whose name has it. PLAYWRIGHT says where its package is, if it is not installed
// here. Each trial is of its own people, and they all go at once, or PLACES of them; and WAIT is for how long one waits for what
// is to be seen, in milliseconds. STAFF_PASSWORD is that of who runs the platform, if it is not that of the others.
const { chromium } = require(process.env.PLAYWRIGHT || 'playwright');
const { mkdirSync } = require('fs');
const [,, at, pictures] = process.argv;
let failed = 0;

const say = (ok, what, why) => { console.log((ok ? 'ok   ' : 'FAIL ') + what + (why ? ': ' + why : '')); if (!ok) failed++; };

// as many trials at once as the machine can show: in a small one each has more time too
const processors = require('os').cpus().length;
let places = +process.env.PLACES || Math.max(2, processors >> 1);
const waiting = [];
const enter = () => places > 0 ? void places-- : new Promise(go => waiting.push(go));
const leave = () => { const next = waiting.shift(); if (next) next(); else places++; };

module.exports = async trials => {
  const browser = await chromium.launch();
  if (pictures) mkdirSync(pictures, { recursive: true });

  // someone at a browser: what they can do, by the words of the page
  const person = async (email, size = { width: 1280, height: 900 }, locale = 'es-UY') => {
    const context = await browser.newContext({ viewport: size, locale });
    const page = await context.newPage();
    page.setDefaultTimeout(+process.env.WAIT || (processors < 8 ? 30000 : 9000));
    const wrong = [];
    page.on('pageerror', e => wrong.push(String(e)));
    page.on('response', r => r.status() >= 500 && wrong.push(r.status() + ' ' + r.url()));
    if (email) {
      const r = await context.request.post(at + '/sesion', { data: { email, password: email === 'equipo@example.com' && process.env.STAFF_PASSWORD || 'demo12345' } });
      if (!r.ok()) throw new Error(email + ' cannot sign in: ' + r.status());
    }
    const me = {
      page, wrong, context,
      go: path => page.goto(at + path),
      click: (name, n = 0) => page.getByRole('button', { name, exact: true }).nth(n).click(),
      follow: (name, n = 0) => page.getByRole('link', { name, exact: true }).nth(n).click(),
      // the page gives the focus two frames after what was pressed: who writes before that, which
      // nobody does by hand, has it taken away, and the text goes in another field
      write: async (label, text) => {
        await page.evaluate(() => new Promise(go => { let n = 4; const next = () => n-- ? requestAnimationFrame(next) : go(); next(); }));
        await page.getByLabel(label, { exact: true }).fill(text);
      },
      pick: (label, option) => page.getByLabel(label, { exact: true }).selectOption({ label: option }),
      choose: text => page.getByText(text, { exact: true }).first().click(),
      // the benefit of the channel that has a product
      find: async product => { await page.goto(at + '/canal'); await page.getByLabel('Buscar', { exact: true }).fill(product); await page.locator('.covers a').first().click(); await page.locator('.offers').waitFor(); },
      see: text => page.getByText(text).first().waitFor(),
      // what is wrong is said, and then the focus goes there: until it does, nobody writes
      wronged: () => page.locator('.wrong').first().waitFor().then(() => page.waitForTimeout(200)),
      picture: (name, of = page) => pictures && of.waitForTimeout(700).then(() => of.screenshot({ path: `${pictures}/${name}.png` })),
      call: async (name, body) => (await context.request.post(`${at}/calls/${name}`, { data: JSON.stringify(body ?? []), headers: { 'Content-Type': 'application/json' } })).json(),
    };
    return me;
  };

  const trial = async (what, go) => {
    if (process.env.ONLY && !what.includes(process.env.ONLY)) return;
    const people = [];
    await enter();
    try {
      await go(async (...a) => { const p = await person(...a); people.push(p); return p; });
      const wrong = people.flatMap(p => p.wrong);
      say(wrong.length === 0, what, wrong.join('; '));
    } catch (e) {
      say(false, what, String(e).split('\n').slice(0, 3).join(' '));
      // what each of them had in front, which is what there is to know of it where it cannot be done again
      for (const p of people) console.log('       ' + p.page.url() + ' ' + p.wrong.join('; ') + '\n       ' + (await p.page.locator('main').innerText({ timeout: 2000 }).catch(() => 'nothing')).replace(/\s*\n\s*/g, ' / ').slice(0, 700));
      if (pictures) for (const [i, p] of people.entries()) await p.page.screenshot({ path: `${pictures}/failed-${what.replace(/\W+/g, '-')}-${i}.png`, fullPage: true }).catch(() => {});
    }
    for (const p of people) await p.context.close();
    leave();
  };

  // what one buys, of a product by its name: its code, if it is seen
  const buy = async (someone, product, fill = async () => {}) => {
    await someone.find(product);
    await someone.page.locator('.offers > li', { hasText: product }).getByRole('button').first().click();
    await someone.page.locator('.buying input:focus').waitFor(); // opening it takes the focus there
    await someone.write('Tu nombre', 'Pruebas');
    await fill();
    await someone.page.locator('.buying button[type=submit]').click();
    await someone.see('Listo, es tuyo.');
    // of what is said, whether there is one: to count them could be to come before it
    return await someone.page.getByText('El código es').count() ? someone.page.locator('.buying .code').innerText() : '';
  };

  await Promise.all(trials({ trial, buy }));
  await browser.close();
  console.log(failed ? failed + ' failed' : 'all well');
  process.exit(failed ? 1 : 0);
};
