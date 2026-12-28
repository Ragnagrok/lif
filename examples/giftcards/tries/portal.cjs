// The portal as people use it, in a browser: Demo.hgo, then Server.hgo all PORT,
// and node tries/portal.cjs http://localhost:PORT [DIRECTORY FOR PICTURES]
// PLAYWRIGHT says where its package is, if it is not installed here. Each trial
// is of its own people, and they all go at once.
const { chromium } = require(process.env.PLAYWRIGHT || 'playwright');
const { writeFileSync, mkdirSync } = require('fs');
const [,, at, pictures] = process.argv;
let failed = 0;

const say = (ok, what, why) => { console.log((ok ? 'ok   ' : 'FAIL ') + what + (why ? ': ' + why : '')); if (!ok) failed++; };

(async () => {
  const browser = await chromium.launch();
  if (pictures) mkdirSync(pictures, { recursive: true });

  // someone at a browser: what they can do, by the words of the page
  const person = async (email, size = { width: 1280, height: 900 }) => {
    const context = await browser.newContext({ viewport: size, locale: 'es-UY' });
    const page = await context.newPage();
    page.setDefaultTimeout(9000);
    const wrong = [];
    page.on('pageerror', e => wrong.push(String(e)));
    page.on('response', r => r.status() >= 500 && wrong.push(r.status() + ' ' + r.url()));
    if (email) {
      const r = await context.request.post(at + '/sesion', { data: { email, password: 'demo12345' } });
      if (!r.ok()) throw new Error(email + ' cannot sign in: ' + r.status());
    }
    const me = {
      page, wrong, context,
      go: path => page.goto(at + path),
      click: (name, n = 0) => page.getByRole('button', { name, exact: true }).nth(n).click(),
      follow: (name, n = 0) => page.getByRole('link', { name, exact: true }).nth(n).click(),
      write: (label, text) => page.getByLabel(label, { exact: true }).fill(text),
      pick: (label, option) => page.getByLabel(label, { exact: true }).selectOption({ label: option }),
      choose: text => page.getByText(text, { exact: true }).first().click(),
      see: text => page.getByText(text).first().waitFor(),
      // what is wrong is said, and then the focus goes there: until it does, nobody writes
      wronged: () => page.locator('.wrong').first().waitFor().then(() => page.waitForTimeout(200)),
      picture: name => pictures && page.waitForTimeout(700).then(() => page.screenshot({ path: `${pictures}/${name}.png` })),
      call: async (name, body) => (await context.request.post(`${at}/calls/${name}`, { data: JSON.stringify(body ?? []), headers: { 'Content-Type': 'application/json' } })).json(),
    };
    return me;
  };

  const trial = async (what, go) => {
    const people = [];
    try {
      await go(async (...a) => { const p = await person(...a); people.push(p); return p; });
      const wrong = people.flatMap(p => p.wrong);
      say(wrong.length === 0, what, wrong.join('; '));
    } catch (e) {
      say(false, what, String(e).split('\n').slice(0, 3).join(' '));
      if (pictures) for (const [i, p] of people.entries()) await p.page.screenshot({ path: `${pictures}/failed-${what.replace(/\W+/g, '-')}-${i}.png`, fullPage: true }).catch(() => {});
    }
    for (const p of people) await p.context.close();
  };

  // what one buys, of a product by its name: its code
  const buy = async (someone, product, fill = async () => {}) => {
    await someone.go('/canal');
    await someone.page.locator('.offers > li', { hasText: product }).getByRole('button').first().click();
    await someone.write('Tu nombre', 'Pruebas');
    await fill();
    await someone.page.locator('.buying button[type=submit]').click();
    await someone.see('Listo, es tuyo.');
    return someone.page.locator('.buying .code').innerText();
  };

  await Promise.all([
    trial('a card is bought, and spent in parts', async person => {
      const buyer = await person(), ana = await person('ana@example.com');
      const code = await buy(buyer, 'Gift card de $ 1.000');
      await ana.go('/'); await ana.write('¿Te traen un código?', code.toLowerCase()); await ana.click('Buscar');
      await ana.pick('Estás en', 'Pocitos');
      await ana.see(/Vence el/); await ana.write('Cuánto usa ahora', '300'); await ana.picture('ticket');
      await ana.click('Canjear $ 300'); await ana.see('Le quedan $ 700.'); await ana.picture('torn');
      await ana.click('Canjear otro'); await ana.write('Código', code); await ana.click('Buscar');
      await ana.write('Cuánto usa ahora', '900'); await ana.click('Canjear'); await ana.see('Es más que el saldo que le queda');
      await ana.write('Cuánto usa ahora', ''); await ana.click('Canjear $ 700'); await ana.see(/Se usaron \$ 700/);
      await ana.click('Canjear otro'); await ana.write('Código', code); await ana.click('Buscar'); await ana.see('Este código ya se canjeó.'); await ana.picture('used');
      await buyer.follow('Ver mis compras'); await buyer.see('Usado'); await buyer.picture('bought');
    }),
    trial('what was done and had no answer is not done twice', async person => {
      const buyer = await person(), bruno = await person('bruno@example.com');
      // the server does it, and the network loses what it says, once
      const lose = async (who, call) => { let lost = false; await who.page.route('**/calls/' + call, async route => { if (lost) return route.continue(); lost = true; await route.fetch(); await route.abort(); }); };
      await lose(buyer, 'buy'); await buyer.go('/canal'); const li = buyer.page.locator('.offers > li', { hasText: 'Gift card a elección' }); await li.getByRole('button').first().click();
      await buyer.write('Tu nombre', 'Red cortada'); await buyer.write('De cuánto', '2.000'); await buyer.page.locator('.buying button[type=submit]').click(); await buyer.page.locator('.buying .wrong').waitFor(); await buyer.page.locator('.buying button[type=submit]').click(); await buyer.see('Listo, es tuyo.');
      const code = await buyer.page.locator('.buying .code').innerText(); await buyer.follow('Ver mis compras'); await buyer.see(code); if (await buyer.page.locator('.ticket').count() !== 1) throw new Error('it was bought twice');
      await lose(bruno, 'confirm'); await bruno.go('/canjear'); await bruno.pick('Estás en', 'Centro'); await bruno.write('Código', code); await bruno.click('Buscar'); await bruno.write('Cuánto usa ahora', '500');
      await bruno.click('Canjear $ 500'); await bruno.page.locator('.notice.bad').waitFor(); await bruno.click('Canjear $ 500'); await bruno.see('Le quedan $ 1.500.');
    }),
    trial('a voucher asks for the document, on a phone', async person => {
      const phone = { width: 390, height: 800 }, buyer = await person(null, phone), carla = await person('carla@example.com', phone);
      const code = await buy(buyer, 'Merienda para dos');
      await carla.go('/canjear'); await carla.write('Código', code); await carla.click('Buscar');
      await carla.see('La persona todavía no cargó sus datos'); await carla.click('Buscar otro código');
      await buyer.follow('Ver mis compras'); await buyer.click('Completarlos'); await buyer.write('Número de documento', '4.123.456-7'); await buyer.write('Nombre completo', 'Lucía Prueba'); await buyer.click('Guardar mis datos'); await buyer.see('Datos guardados');
      await carla.write('Código', code); await carla.click('Buscar');
      const document = carla.page.locator('#document'); await document.fill('1.111.111-1'); await carla.click('Verificar el documento'); await carla.see(/No coincide/); await carla.picture('document');
      await document.fill('41234567'); await carla.click('Verificar el documento'); await carla.see(/Documento verificado/);
      await carla.click('Canjear'); await carla.see('Canjeado'); await carla.picture('torn-phone');
      await carla.click('Menú'); await carla.picture('menu-phone'); await carla.follow('Canjes'); await carla.see(code);
    }),
    trial('a new merchant signs up and gets ready to sell', async person => {
      const n = Date.now(), email = `nueva${n}@example.com`, eva = await person(), staff = await person('equipo@example.com');
      await eva.go('/entrar'); await eva.follow('Creá tu cuenta');
      await eva.click('Crear la cuenta'); await eva.wronged();
      await eva.page.getByText(/^Gift cards: saldo/).click(); await eva.page.getByText(/^Descuentos: un/).click();
      await eva.write('Nombre de tu comercio', 'Librería ' + n); await eva.write('Tu nombre', 'Eva Prueba'); await eva.write('Tu email', email); await eva.write('Tu celular', '099 555 123'); await eva.write('Contraseña', 'secreta123');
      await eva.page.getByText('Acepto los Términos y Condiciones').click(); await eva.click('Crear la cuenta'); await eva.see('Confirmá tu email');
      await eva.write('Código', '000000'); await eva.click('Confirmar'); await eva.wronged();
      let code; for (let i = 0; i < 40 && !code; i++) { const mails = await staff.call('mail'); const [, , body] = mails.find(m => m[0] === email) || []; code = body && (body.match(/\b\d{6}\b/) || [])[0]; if (!code) await eva.page.waitForTimeout(200); }
      await eva.write('Código', code); await eva.click('Confirmar'); await eva.see('Primeros pasos'); await eva.picture('first-steps');
      await eva.go('/catalogo'); await eva.follow('Crear el primero'); await eva.write('Nombre', 'Para leer'); await eva.write('Monto', '1.500'); await eva.click('Crear el producto');
      await eva.page.getByRole('heading', { name: 'Para leer' }).waitFor(); await eva.follow('Cargar códigos'); await eva.write('Cuántos', '25'); await eva.click('Cargar el lote'); await eva.see('25 códigos'); await eva.click('Activar'); await eva.see('Activo');
      await eva.go('/sucursales'); await eva.click('Nueva sucursal'); await eva.write('Nombre', 'La única'); await eva.write('Dirección', 'Colonia 10'); await eva.write('Ciudad', 'Montevideo'); await eva.click('Guardar la sucursal'); await eva.page.locator('td', { hasText: 'La única' }).waitFor();
      await eva.go('/publicaciones'); await eva.follow('Crear la primera'); await eva.page.locator('#products').getByText(/Para leer/).click(); await eva.write('En pocas palabras', 'Un libro, el que elija.'); await eva.click('Crear la publicación'); await eva.see('Antes de que salga, falta:');
      const [c] = await Promise.all([eva.page.waitForEvent('filechooser'), eva.click('Agregar una foto')]); await c.setFiles(__dirname + '/../demo/snack.png'); await eva.page.locator('.photos img').waitFor();
      await eva.write('Reserva', 'Con un día'); await eva.click('Ver cómo quedan'); await eva.see(/Reserva: Con un día|Con un día/); await eva.click('Están bien: guardar'); await eva.see('Condiciones guardadas'); await eva.picture('publication');
      await staff.go('/plataforma/comercios'); await staff.see('Librería ' + n);
    }),
    trial('a lot is changed after seeing what that does', async person => {
      const bruno = await person('bruno@example.com');
      await bruno.go('/catalogo/nuevo?tipo=GiftCard'); const name = 'Tarjeta ' + Date.now();
      await bruno.click('Crear el producto'); await bruno.wronged();
      await bruno.write('Nombre', name); await bruno.write('Monto', '2.000'); await bruno.click('Crear el producto'); await bruno.page.getByRole('heading', { name }).waitFor();
      await bruno.follow('Cargar códigos'); await bruno.write('Cuántos', 'muchos'); await bruno.click('Cargar el lote'); await bruno.see('Escribí cuántos códigos');
      await bruno.write('Cuántos', '10'); await bruno.click('Cargar el lote'); await bruno.see('10 códigos'); await bruno.click('Activar'); await bruno.see('Ya se puede vender');
      await bruno.click('Extender'); await bruno.choose('Unos días después de la venta'); await bruno.write('Días', '100'); await bruno.click('Ver qué cambia'); await bruno.see(/más de 365 días/);
      await bruno.write('Días', '500'); await bruno.click('Ver qué cambia'); await bruno.see('Esto es lo que va a cambiar:'); await bruno.picture('change');
      await bruno.click('Confirmar el cambio'); await bruno.see('A los 500 días de la compra');
      await bruno.click('Poner en pausa'); await bruno.see('En pausa'); await bruno.click('Terminar'); await bruno.click('Terminarlo'); await bruno.page.locator('.mark', { hasText: 'Terminado' }).waitFor();
    }),
    trial('a payout goes from the invoice to a complaint', async person => {
      const diego = await person('diego@example.com'), staff = await person('equipo@example.com');
      await diego.go('/liquidaciones'); await diego.page.locator('tr', { hasText: 'Falta tu factura' }).getByRole('link').click();
      const file = (name, body) => ({ name, mimeType: 'application/pdf', buffer: Buffer.from(body) });
      const choose = async f => { const [c] = await Promise.all([diego.page.waitForEvent('filechooser'), diego.click('Subir la factura')]); await c.setFiles(f); };
      await choose(file('nota.pdf', 'not a PDF')); await diego.page.locator('.notice.bad').waitFor();
      await choose(file('factura.pdf', '%PDF-1.4\n' + Date.now() + '\n%%EOF')); await diego.see('Factura en revisión');
      const name = await diego.page.locator('h1').innerText(), of = () => staff.page.locator('article', { hasText: name });
      await staff.go('/plataforma/liquidaciones'); await of().getByRole('button', { name: 'Aprobar la factura' }).click(); await of().getByRole('button', { name: 'Marcar como pagada' }).click();
      await staff.write('Referencia de la transferencia', 'TRF-9'); await staff.click('Confirmar el pago'); await of().getByText('Pagada').waitFor();
      await diego.page.reload(); await diego.click('Algo no cuadra'); await diego.write('¿Qué no cuadra?', 'Faltan $ 10'); await diego.click('Avisar'); await diego.see('Estamos revisando lo que nos contaste:'); await diego.picture('payout');
    }),
    trial('what a role does not have is not there', async person => {
      const diego = await person('diego@example.com');
      await diego.go('/'); await diego.page.locator('.side a').first().waitFor();
      const links = await diego.page.locator('.side li a').allInnerTexts();
      if (links.includes('Canjear') || links.includes('Equipo') || !links.includes('Liquidaciones')) throw new Error('its menu is ' + links);
      await diego.go('/canjear'); await diego.see('Esta página no está'); await diego.click('Salir'); await diego.see('Entrá a tu comercio');
      await diego.write('Email', 'diego@example.com'); await diego.write('Contraseña', 'demo99999'); await diego.click('Entrar'); await diego.wronged();
      await diego.write('Contraseña', 'demo12345'); await diego.click('Entrar'); await diego.see('Hola, Diego');
    }),
    trial('many codes at once, and their sheet', async person => {
      const buyer = await person(), bruno = await person('bruno@example.com');
      const codes = [await buy(buyer, 'Gift card de $ 1.000'), await buy(buyer, 'El segundo café'), 'NOEXISTE1234'];
      await bruno.go('/canjear/varios'); await bruno.write('Códigos', codes.join('\n')); await bruno.pick('Se canjean en', 'Centro'); await bruno.click('Revisar los códigos');
      await bruno.see('Todavía no canjeaste nada'); await bruno.see('No pasan: 1'); await bruno.picture('bulk'); await bruno.click('Canjear 2 códigos'); await bruno.see('Terminó: pasaron 2 de 2.');
      const [d] = await Promise.all([bruno.page.waitForEvent('download'), bruno.follow('Descargar el resultado')]); if (d.suggestedFilename() !== 'canjes.csv') throw new Error('it is ' + d.suggestedFilename());
      await bruno.go('/exportaciones'); await bruno.click('Armar la planilla'); const get = bruno.page.getByRole('link', { name: 'Descargar' }).first();
      for (let i = 0; i < 30 && !(await get.count()); i++) { await bruno.page.waitForTimeout(200); await bruno.click('Actualizar'); }
      const [s] = await Promise.all([bruno.page.waitForEvent('download'), get.click()]); if (!/csv$/.test(s.suggestedFilename())) throw new Error('it is ' + s.suggestedFilename());
    }),
    trial('the team, the keys and a branch', async person => {
      const ana = await person('ana@example.com'), n = Date.now();
      await ana.go('/equipo'); await ana.click('Invitar'); await ana.write('Nombre', 'Rita Prueba'); await ana.write('Email', `rita${n}@example.com`); await ana.click('Enviar la invitación'); await ana.see(`rita${n}@example.com`);
      await ana.go('/desarrolladores'); await ana.click('Crear una clave'); await ana.write('Qué sistema la va a usar', 'Caja ' + n); await ana.click('Crear la clave'); await ana.see('Copiá la clave ahora'); await ana.see('Caja ' + n);
      await ana.go('/sucursales'); await ana.click('Nueva sucursal'); await ana.write('Nombre', 'Puerto ' + n); await ana.write('Dirección', 'Rambla 1'); await ana.write('Ciudad', 'Montevideo'); await ana.click('Guardar la sucursal'); await ana.see('Puerto ' + n);
      const row = ana.page.locator('tr', { hasText: 'Puerto ' + n }); await row.getByRole('button', { name: 'Borrar' }).click(); await row.getByRole('button', { name: 'Borrarla' }).click(); await ana.see('Sucursal borrada');
      await ana.go('/historial'); await ana.see('Caja ' + n);
    }),
    trial('the numbers, by day and by the keyboard', async person => {
      const ana = await person('ana@example.com');
      await ana.go('/metricas'); await ana.see('Vendido en UYU'); await ana.page.locator('.columns li').nth(3).focus(); await ana.page.locator('.columns li').nth(3).locator('.tip').waitFor(); await ana.picture('numbers');
      await ana.pick('Agrupar por', 'Semana'); await ana.page.waitForFunction(() => document.querySelectorAll('.columns')[0].children.length > 12);
      await ana.pick('Canjes en', 'Centro'); await ana.page.getByText('Ver como tabla').first().click(); await ana.page.locator('td', { hasText: 'Semana del' }).first().waitFor();
    }),
  ]);
  await browser.close();
  console.log(failed ? failed + ' failed' : 'all well');
  process.exit(failed ? 1 : 0);
})();
