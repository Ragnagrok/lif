// What those who run the platform do, in a browser, as portal.cjs does the rest:
// node tries/portal-staff.cjs http://localhost:PORT [DIRECTORY FOR PICTURES]
const phone = { width: 390, height: 800 };
// a merchant of one's own, which nobody else touches: its number and who runs it
const merchant = async (staff, person, name) => {
  const email = `${name.replace(/\W/g, '')}@example.com`.toLowerCase();
  await staff.go('/plataforma/comercios'); await staff.click('Nuevo comercio');
  await staff.write('Nombre del comercio', name); await staff.page.getByText('Gift cards', { exact: true }).click(); await staff.write('Quién lo va a administrar', 'Ema Prueba'); await staff.write('Su email', email);
  await staff.click('Crearlo e invitar'); await staff.page.getByRole('heading', { name }).waitFor();
  const { rows } = await staff.call('mail', { text: email, which: '', page: 0 });
  const link = rows[0].body.match(/http\S+(\/invitacion\S+)/)[1];
  const ema = await person();
  await ema.go(link); await ema.see('Entrás como Administrador.');
  return { ema, email, n: staff.page.url().match(/\d+$/)[0] };
};

require('./people.cjs')(({ trial, buy }) => [
  trial('what waits is seen at once, and goes to where it is done', async person => {
    const staff = await person('equipo@example.com');
    await staff.go('/'); await staff.see('Lo que espera'); await staff.page.locator('.steps, .empty').waitFor(); await staff.picture('staff-start');
    await staff.go('/plataforma/liquidaciones?ver=toPay'); await staff.page.locator('article').first().waitFor(); await staff.picture('staff-payouts');
  }),
  trial('a merchant that the platform makes accepts the terms, and a person approves it', async person => {
    const staff = await person('equipo@example.com'), name = 'Panadería ' + Date.now();
    const { ema, n } = await merchant(staff, person, name);
    await ema.write('Contraseña', 'secreta123'); await ema.click('Entrar'); await ema.wronged(); await ema.picture('staff-invited');
    await ema.page.getByText(/^Acepto los Términos/).click(); await ema.click('Entrar'); await ema.see('Primeros pasos');
    await staff.page.reload(); await staff.click('Pedir cambios'); await staff.click('Pedírselo'); await staff.wronged();
    await staff.write('Qué tiene que cambiar', 'Falta una foto del local'); await staff.click('Pedírselo'); await staff.see('Le pedimos: Falta una foto del local'); await staff.picture('staff-asked');
    await staff.click('Aprobar'); await staff.see(/Al perfil le falta/);
    await staff.click('Dar de baja'); await staff.write('Motivo de la baja', 'Era de prueba'); await staff.click('Dar de baja la cuenta'); await staff.page.locator('.mark', { hasText: 'De baja' }).waitFor();
    await ema.go('/'); await ema.see(`La cuenta de ${name} está de baja`); await ema.picture('staff-closed');
    await staff.go(`/plataforma/comercios/${n}/historial`); await staff.see('Dio de baja la cuenta: Era de prueba'); await staff.see(/Romina Paz/);
  }),
  trial('a name and a value are corrected, and the merchant reads it', async person => {
    const staff = await person('equipo@example.com'), bruno = await person('bruno@example.com'), name = 'Taza ' + Date.now();
    await bruno.go('/catalogo/nuevo?tipo=GiftCard'); await bruno.write('Nombre', name); await bruno.write('Monto', '1.400'); await bruno.click('Guardar y salir'); await bruno.page.getByRole('heading', { name }).waitFor();
    await staff.go('/plataforma/comercios'); await staff.write('Nombre, razón social, número fiscal o email', 'aurora'); await staff.click('Buscar'); await staff.page.locator('tbody tr').nth(1).waitFor({ state: 'detached' }); await staff.picture('staff-merchants'); await staff.follow('Café Aurora');
    await staff.see('Datos fiscales'); await staff.picture('staff-file'); await staff.follow('Productos');
    const card = staff.page.locator('article', { hasText: name });
    await card.getByRole('button', { name: 'Corregir el valor' }).click(); await staff.write('Valor correcto', '1.500'); await staff.click('Corregirlo'); await staff.wronged(); await staff.write('Por qué se corrige', 'Faltaban cien'); await staff.picture('staff-correct'); await staff.click('Corregirlo'); await card.getByText('$ 1.500').first().waitFor();
    await card.getByRole('button', { name: 'Cambiar el nombre' }).click(); await staff.write('Nombre nuevo', name + ' grande'); await staff.click('Cambiarlo'); await staff.see(name + ' grande');
    await bruno.go('/historial'); await bruno.see(`Corrigió el valor de ${name}: $ 1.400 → $ 1.500. Faltaban cien`);
  }),
  trial('an account is seen whole before it is verified, and one is loaded for a merchant', async person => {
    const staff = await person('equipo@example.com'), hugo = await person('hugo@example.com');
    await staff.go('/plataforma/comercios?ver=waiting'); await staff.follow('Librería del Puerto');
    await staff.see(/Banco del Sur, ARS, termina en 5201/); await staff.click('Ver los datos'); await staff.see('2850590940090418135201'); await staff.see('No es la razón social'); await staff.see('Ver la constancia'); await staff.picture('staff-bank');
    await staff.click('Rechazarla'); await staff.write('Por qué no sirve', 'El titular tiene que ser la empresa'); await staff.click('Rechazarla'); await staff.see('Rechazada: El titular tiene que ser la empresa');
    await staff.click('Cargarle una cuenta'); await staff.write('Banco', 'Banco del Norte'); await staff.write('CBU o CVU', '2850590940090418135201'); await staff.click('Cargarla ya verificada'); await staff.wronged(); await staff.picture('staff-bank-load');
    await staff.write('CUIT o CUIL del titular', '30-71234567-1'); await staff.click('Cargarla ya verificada'); await staff.see(/Banco del Norte, ARS, termina en 5201/);
    await hugo.go('/banco'); await hugo.see('La cargamos nosotros, con los datos que nos mandaste.');
    await hugo.go('/historial'); await hugo.see('Abrió los datos de la cuenta de Banco del Sur terminada en 5201');
  }),
  trial('who is billed in each country is loaded', async person => {
    const staff = await person('equipo@example.com'), chile = staff.page.locator('article', { hasText: 'Chile' });
    await staff.go('/plataforma/facturacion'); await staff.see('210000000018');
    await chile.getByRole('button').first().click(); await staff.click('Guardarla'); await staff.wronged(); await staff.write('Razón social', 'Regalos Chile SpA'); await staff.write('Número fiscal', '76.123.456-7'); await staff.write('Domicilio', 'Providencia 100, Santiago'); await staff.click('Guardarla'); await chile.getByText('Regalos Chile SpA').waitFor(); await staff.picture('staff-billed');
  }),
  trial('a branch is put on the map, turned off and eliminated', async person => {
    const bruno = await person('bruno@example.com'), name = 'Shopping ' + Date.now(), row = bruno.page.locator('tr', { hasText: name });
    await bruno.go('/sucursales'); await bruno.click('Crear sucursal'); await bruno.write('Nombre', name); await bruno.write('Dirección', 'Rambla 200'); await bruno.write('Ciudad', 'Montevideo'); await bruno.write('Teléfono', '2901 2345'); await bruno.click('Guardar la sucursal'); await bruno.wronged(); await bruno.see(/Tiene que ser un celular/);
    await bruno.write('Teléfono', '099 555 123'); await bruno.see('Queda +598 99555123'); await bruno.picture('branch-form'); await bruno.click('Guardar la sucursal'); await row.getByText('Sin ubicar').waitFor(); await bruno.see('Ubicá tu local'); await bruno.picture('branches');
    await row.getByRole('button', { name: 'Editar' }).click(); await bruno.write('Lugar en el mapa', '-34.91,-56.15'); await bruno.click('Guardar la sucursal'); await row.getByText('Ubicada').waitFor();
    await row.getByRole('button', { name: 'Activa', exact: true }).click(); await row.getByText('Inactiva').waitFor();
    await row.getByRole('button', { name: 'Eliminar' }).click(); await row.getByRole('button', { name: 'Eliminarla' }).click(); await row.waitFor({ state: 'detached' });
  }),
  trial('a role is changed after seeing what it does, and an invitation goes to another address', async person => {
    const ana = await person('ana@example.com'), n = Date.now(), row = ana.page.locator('tr', { hasText: 'Rita ' + n });
    await ana.go('/equipo'); await ana.click('Invitar a alguien'); await ana.write('Nombre', 'Rita ' + n); await ana.write('Email', `ritta${n}@example.com`); await ana.click('Enviar invitación');
    await row.getByRole('button', { name: 'Reenviar invitación' }).click(); await ana.write('El email de Rita ' + n, `rita${n}@example.com`); await ana.click('Reenviar'); await row.getByText(`rita${n}@example.com`).waitFor();
    await row.getByRole('button', { name: 'Cambiar el rol' }).click(); await ana.page.locator('.change').getByText('Administración', { exact: true }).click(); await ana.see(/pasa de/); await ana.picture('role'); await ana.page.locator('.change button[type=submit]').click(); await row.getByText('Administración').waitFor();
    await row.getByRole('button', { name: 'Editar sucursales' }).click(); await ana.page.locator('.change').getByText('Centro').click(); await ana.click('Guardar'); await row.getByText('Centro').waitFor(); await ana.picture('team');
    await row.getByRole('button', { name: 'Eliminar' }).click(); await row.getByRole('button', { name: 'Eliminar del equipo' }).click(); await row.waitFor({ state: 'detached' });
    await ana.go('/historial'); await ana.see(`Puso a Rita ${n} en Centro`);
  }),
  trial('a key is seen once, and Configuración goes to where each thing is', async person => {
    const ana = await person('ana@example.com'), n = Date.now(), row = ana.page.locator('tr', { hasText: 'Caja ' + n });
    await ana.go('/configuracion'); await ana.see('Las claves para tus sistemas'); await ana.picture('settings'); await ana.page.getByRole('link', { name: 'Ir a Desarrolladores' }).click(); await ana.see('Volver a Configuración');
    await ana.click('Crear clave'); await ana.write('Nombre', 'Caja ' + n); await ana.click('Crear'); await ana.see('Tu clave secreta'); await row.getByText('Sin vencimiento').waitFor(); await ana.picture('key'); await ana.page.context().grantPermissions(['clipboard-read', 'clipboard-write']); await ana.click('Copiar'); await ana.see('Copiada'); if (!/^gck_/.test(await ana.page.evaluate(() => navigator.clipboard.readText()))) throw new Error('it was not copied'); await ana.click('Lo guardé'); await ana.page.getByText('Tu clave secreta').waitFor({ state: 'detached' });
    await row.getByRole('button', { name: 'Renovar' }).click(); await ana.see(/deja de funcionar en este momento/); await row.getByRole('button', { name: 'Renovar', exact: true }).click(); await ana.see('Tu clave secreta'); await ana.click('Lo guardé');
    await row.getByRole('button', { name: 'Eliminar' }).click(); await row.getByRole('button', { name: 'Eliminarla' }).click(); await row.waitFor({ state: 'detached' });
  }),
  trial('a contact has a mobile and what they are for', async person => {
    const ana = await person('ana@example.com'), n = Date.now();
    await ana.go('/perfil'); await ana.click('Agregar un contacto'); await ana.write('Nombre', 'Eva ' + n); await ana.write('Email', 'eva@example.com'); await ana.write('Celular', '099 555 123'); await ana.click('Agregar'); await ana.wronged();
    await ana.page.locator('#contact-about').getByText('Reclamos').click(); await ana.picture('contact'); await ana.click('Agregar'); const row = ana.page.locator('tr', { hasText: 'Eva ' + n }); await row.getByText('+598 99555123').waitFor(); await row.getByText('Reclamos').waitFor();
  }),
  trial('who is at the counter starts there, with no amounts', async person => {
    const buyer = await person(), carla = await person('carla@example.com', phone), code = await buy(buyer, 'Gift card de $ 1.000');
    await carla.go('/'); await carla.write('Código', code); await carla.click('Validar'); await carla.click('Canjear $ 1.000'); await carla.see(/Se usaron/);
    await carla.go('/'); await carla.see('Hoy en Centro'); await carla.see('¿Un código no pasa?'); await carla.picture('counter-start');
    // a product may have an amount in its name: what is not shown is what was charged
    const heads = await carla.page.locator('main th').allInnerTexts(), said = await carla.page.locator('main').innerText();
    if (heads.join() !== 'Hora,Número,Producto' || /Vendido|Canjeado por|Total/.test(said)) throw new Error('it has amounts: ' + heads);
    await carla.go('/exportaciones'); await carla.page.getByRole('heading', { name: 'Exportaciones' }).waitFor(); if ((await carla.page.locator('main').innerText()).includes('Usos informados')) throw new Error('it offers other sheets');
  }),
  trial('what is near is found first, and says where it is used', async person => {
    for (const [size, name] of [[{ width: 1440, height: 900 }, 'near'], [phone, 'near-phone']]) {
      const who = await person(null, size); const near = who.page.getByRole('button', { name: 'Cerca de mí' }); await who.go('/canal'); const context = who.page.context();
      await near.click(); await who.page.getByText('no nos deja saber dónde estás').waitFor(); await near.click(); await who.page.locator('.covers li').first().waitFor();
      await context.grantPermissions(['geolocation']); await context.setGeolocation({ latitude: -34.9225, longitude: -56.159 }); await near.click();
      await who.page.getByText('Punta Carretas, a 50 m').first().waitFor(); await who.picture(name);
      await who.page.getByText('Punta Carretas, a 50 m').first().click(); await who.page.getByRole('link', { name: 'Ver Punta Carretas en el mapa' }).waitFor(); await who.picture(name + '-inside');
      const wide = await who.page.evaluate(() => document.documentElement.scrollWidth - innerWidth); if (wide > 0) throw new Error(name + ' is wider than its window by ' + wide);
      await context.setGeolocation({ latitude: 40.4, longitude: -3.7 }); await who.go('/canal'); await near.click(); await who.page.getByText('No hay nada a menos de 50 km.').waitFor();
    }
  }),
  trial('the reference of the API is read, and copied from', async person => {
    for (const [size, name] of [[{ width: 1440, height: 900 }, 'reference'], [phone, 'reference-phone']]) {
      const who = await person(null, size); await who.go('/docs/partner'); await who.page.getByRole('heading', { name: 'Confirmar el canje' }).waitFor(); await who.picture(name);
      const wide = await who.page.evaluate(() => document.documentElement.scrollWidth - innerWidth); if (wide > 0) throw new Error(name + ' is wider than its window by ' + wide);
      await who.page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
      if (size === phone) await who.page.locator('nav summary').click();
      await who.page.locator('nav').getByRole('link', { name: 'Validar un código' }).click(); const card = who.page.locator('article', { has: who.page.getByRole('heading', { name: 'Validar un código', exact: true }) });
      await card.getByRole('button', { name: 'Copiar' }).first().click(); await card.getByText('Copiado').waitFor(); const said = await who.page.evaluate(() => navigator.clipboard.readText()); if (!/^curl -X POST .*validate/.test(said)) throw new Error('copied: ' + said); await who.picture(name + '-one');
    }
  }),
  trial('an agreement with decimals, on a phone', async person => {
    const staff = await person('equipo@example.com', phone), { n } = await merchant(staff, person, 'Kiosco ' + Date.now());
    await staff.page.locator('.screen').waitFor(); await staff.picture('staff-file-phone'); await staff.click('Revisarlo y confirmarlo'); await staff.write('Comisión de gift cards (%)', '120'); await staff.click('Confirmar el acuerdo'); await staff.wronged();
    await staff.write('Comisión de gift cards (%)', '12,5'); await staff.click('Confirmar el acuerdo'); await staff.see('12,5 %'); await staff.go(`/plataforma/comercios/${n}/historial`); await staff.see(/gift cards 12,5 %, vouchers 12 %, cada mes y a 30 días/); await staff.picture('staff-past-phone');
  }),
  trial('someone joins the platform, and leaves it', async person => {
    const staff = await person('equipo@example.com'), n = Date.now(), email = `tomas${n}@example.com`;
    await staff.go('/plataforma/equipo'); await staff.click('Sumar a alguien'); await staff.write('Nombre', 'Tomás ' + n); await staff.write('Email', email); await staff.click('Sumarlo'); await staff.see(email);
    const { rows } = await staff.call('mail', { text: email, which: '', page: 0 }), tomas = await person();
    await tomas.go(rows[0].body.match(/http\S+(\/invitacion\S+)/)[1]); await tomas.see(/Vas a llevar la plataforma/); await tomas.write('Contraseña', 'secreta123'); await tomas.click('Entrar'); await tomas.see('Lo que espera');
    await staff.page.reload(); const row = staff.page.locator('tr', { hasText: email }); await row.getByText('Activo').waitFor(); await staff.picture('staff-team'); await row.getByRole('button', { name: 'Sacar' }).click(); await row.getByRole('button', { name: 'Sacarlo del equipo' }).click(); await row.waitFor({ state: 'detached' });
    await tomas.go('/plataforma/comercios'); await tomas.see('Esta página no está');
    await staff.go('/plataforma/correos'); await staff.page.locator('details').first().waitFor(); await staff.picture('staff-mails'); await staff.go('/plataforma/historial'); await staff.page.locator('tbody tr').first().waitFor(); await staff.picture('staff-deeds');
  }),
  trial('the work in the background is for who works here, and nobody else', async person => {
    const staff = await person('equipo@example.com'), ana = await person('ana@example.com');
    await staff.go('/plataforma'); const [work] = await Promise.all([staff.context.waitForEvent('page'), staff.follow('Trabajo de fondo')]);
    await work.getByRole('heading', { name: 'Queues' }).waitFor(); await staff.picture('staff-work', work);
    await work.getByRole('link', { name: 'Planned' }).click(); await work.getByText('close-periods').first().waitFor();
    const seen = await ana.page.goto(new URL('/trabajo', work.url()).href); if (seen.status() !== 403) throw new Error('a merchant sees the work in the background');
  }),
  // the server has to know a provider, which lets everybody in as the same person: tries/Elsewhere.hgo
  trial('who works in the platform comes in with an account of elsewhere, once it is linked', async person => {
    const staff = await person('equipo@example.com'), other = await person();
    await other.go('/entrar'); await other.see('¿Trabajás en la plataforma?'); await other.picture('staff-elsewhere');
    await other.click('Entrar con Google'); await other.see(/no está vinculada a nadie del equipo/); await other.picture('staff-elsewhere-nobody');
    await staff.go('/plataforma/equipo'); await staff.click('Vincular mi cuenta de Google'); await staff.see('Está vinculada: podés entrar con ella.'); await staff.picture('staff-elsewhere-linked');
    await other.click('Entrar con Google'); await other.see('Lo que espera');
    await other.go('/plataforma/equipo'); await other.click('Desvincularla'); await other.page.getByRole('button', { name: 'Vincular mi cuenta de Google' }).waitFor();
    const last = await person(); await last.go('/entrar'); await last.click('Entrar con Google'); await last.see(/no está vinculada a nadie del equipo/);
    const ana = await person('ana@example.com'), r = await ana.context.request.post(new URL('/sesion/externa', staff.page.url()).href);
    if (r.status() !== 403) throw new Error('a merchant links an account: ' + r.status());
  }),
]);
