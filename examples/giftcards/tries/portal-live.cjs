// What is seen while others sell and redeem, with nobody touching the page.
require('./people.cjs')(({ trial, buy }) => [
  trial('what is sold and redeemed appears by itself', async person => {
    const ana = await person('ana@example.com'), home = await person('ana@example.com'), carla = await person('carla@example.com'), bruno = await person('bruno@example.com'), buyer = await person();
    await ana.go('/ventas'); await ana.page.locator('tbody tr').first().waitFor();
    await home.go('/'); await home.see('Hola, Ana'); await carla.go('/'); await carla.see('Hoy en Centro');
    const count = async () => +((await carla.page.locator('.today .lead').innerText()).match(/\d+/) || [0])[0], before = await count();
    // of a sum that nobody else buys, since the others do at the same time
    const row = ana.page.locator('tbody tr', { hasText: '$ 1.730' }); if (await row.count()) throw new Error('it was there');
    const code = await buy(buyer, 'Gift card a elección', () => buyer.write('De cuánto', '1.730')); await row.waitFor();
    await bruno.go('/canjear'); await bruno.pick('Estás en', 'Centro'); await bruno.write('Código', code); await bruno.click('Validar');
    await bruno.write('Monto a canjear', '300'); await bruno.click('Canjear $ 300'); await bruno.see('Le quedan $ 1.430.');
    const number = (await bruno.page.locator('.stamp strong').innerText()).trim();
    await home.see(number); await carla.see(number); await row.getByText('Usado en parte').waitFor();
    if (await count() !== before + 1) throw new Error(`there were ${before}, and now ${await count()}`);
    await ana.picture('sales-live'); await home.picture('home-live'); await carla.picture('counter-live');
  }),
  trial('a connection that is lost is made again, and misses nothing', async person => {
    const ana = await person('ana@example.com'), buyer = await person();
    await ana.go('/ventas'); await ana.page.locator('tbody tr').first().waitFor();
    await ana.context.setOffline(true); await buy(buyer, 'Gift card a elección', () => buyer.write('De cuánto', '1.740')); await ana.context.setOffline(false);
    await ana.page.locator('tbody tr', { hasText: '$ 1.740' }).waitFor();
  }),
  trial('the numbers are remembered, and count what was just sold', async person => {
    const ana = await person('ana@example.com'), buyer = await person();
    const sales = async () => (await ana.call('numbers', { last: 'ThisMonth', since: '', until: '', by: 'month', branch: null })).sales;
    for (let i = 0; i < 2; i++) { const before = await sales(); await buy(buyer, 'El segundo café'); if (!(await sales() > before)) throw new Error('they are ' + before + ' and then ' + await sales()); }
  }),
  trial('what one is told appears by itself, and is read once', async person => {
    const phone = { width: 390, height: 800 }, ana = await person('ana@example.com'), too = await person('ana@example.com', phone), diego = await person('diego@example.com');
    const link = ana.page.locator('.side a', { hasText: 'Avisos' }), waiting = async () => +((await link.innerText()).match(/\d+/) || [0])[0];
    await ana.go('/'); await ana.see(/^Avisos \(\d+\)$/); const before = await waiting(); await too.go('/avisos'); await too.see('Recibirlos también por mail');
    await diego.go('/banco'); await diego.click('Cargar otra cuenta'); await diego.pick('País del banco', 'Argentina'); await diego.write('Titular', 'Aurora Cafés SRL'); await diego.write('Banco', 'Banco del Sur');
    await diego.write('CBU o CVU', '2850590940090418135201'); await diego.write('CUIT o CUIL del titular', '20-12345678-6'); await diego.click('Guardar'); await diego.see('Banco del Sur •••• 5201');
    await ana.see(`Avisos (${before + 1})`); await too.see('Se cargó una cuenta bancaria'); await link.click(); await ana.see(/cargó una cuenta de Banco del Sur en ARS/); await ana.picture('notices'); await too.picture('notices-phone');
    await ana.click('Marcar como leído'); await ana.see(before ? `Avisos (${before})` : /^Avisos$/); if (before) await ana.click('Marcar todos como leídos');
    await ana.page.locator('.side').getByText('Avisos', { exact: true }).waitFor(); await too.page.locator('.letter .mark').first().waitFor({ state: 'detached' });
    await ana.page.getByLabel('Recibirlos también por mail').uncheck(); await too.page.waitForFunction(() => !document.querySelector('#mails').checked); await ana.picture('notices-read');
    await ana.page.getByLabel('Recibirlos también por mail').check(); await too.page.waitForFunction(() => document.querySelector('#mails').checked);
  }),
  trial('what is asked with a filter is told with it', async person => {
    const ana = await person('ana@example.com'), buyer = await person();
    const asked = []; ana.page.on('request', r => { if (r.url().includes('/live/')) asked.push(decodeURIComponent(r.url())); });
    await ana.go('/ventas'); await ana.page.locator('tbody tr').first().waitFor(); await ana.pick('Tipo', 'Voucher');
    await ana.page.waitForFunction(() => [...document.querySelectorAll('tbody tr')].every(r => /Voucher/i.test(r.innerText)));
    await buy(buyer, 'Gift card de $ 1.000'); await ana.page.waitForTimeout(1500);
    if (await ana.page.locator('tbody tr', { hasText: 'Gift card de $ 1.000' }).count()) throw new Error('a gift card is among the vouchers');
    if (!asked.some(u => u.includes('Voucher'))) throw new Error('it was asked ' + asked);
  }),
]);
