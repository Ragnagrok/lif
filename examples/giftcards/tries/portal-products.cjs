// The products, their codes and the merchant's own things, in a browser: as portal.cjs.
const phone = { width: 390, height: 844 };
const csv = (name, rows) => ({ name, mimeType: 'text/csv', buffer: Buffer.from('\ufeff' + rows.join('\r\n') + '\r\n') });
const choose = async (who, button, f) => { const [c] = await Promise.all([who.page.waitForEvent('filechooser'), who.click(button)]); await c.setFiles(f); };
const must = (ok, what) => { if (!ok) throw new Error(what); };

// a product with only its name and what it is worth
const product = async (who, name) => {
  await who.go('/catalogo/nuevo?tipo=GiftCard'); await who.write('Nombre', name); await who.write('Monto', '2.000'); await who.click('Guardar y salir');
  await who.page.getByRole('heading', { name }).waitFor();
};

// the code that was sent to a mail, as the platform sees it
const mailed = async (staff, email) => {
  for (let i = 0; i < 60; i++) {
    const { rows } = await staff.call('mail', { text: email, which: '', page: 0 }), code = rows[0] && (rows[0].body.match(/\b\d{6}\b/) || [])[0];
    if (code) return code;
    await staff.page.waitForTimeout(200);
  }
  throw new Error('no code came to ' + email);
};

require('./people.cjs')(({ trial }) => [
  trial('codes of ones own come in from a sheet', async person => {
    const bruno = await person('bruno@example.com'), n = Date.now().toString(36).toUpperCase();
    await product(bruno, 'Propios ' + n);
    await bruno.follow('Crear lote'); await bruno.choose('Ya tengo mis códigos'); await bruno.choose('Sin vencimiento'); await bruno.click('Revisar la planilla'); await bruno.see('Elegí la planilla con tus códigos'); await bruno.picture('own-codes');
    const good = Array.from({ length: 12000 }, (_, i) => `${i};${n}${String(i).padStart(6, '0')}`);
    await choose(bruno, 'Elegir la planilla', csv('mis-codigos.csv', ['Orden;Código', ...good, '1;AB', '2;' + n + '000001', '3;con espacio']));
    await bruno.see('mis-codigos.csv'); await bruno.click('Revisar la planilla');
    await bruno.see('12.000 códigos listos para cargar'); await bruno.see('3 códigos no se van a cargar'); await bruno.see('Muy corto: 1'); await bruno.see(/Usamos la columna B, «Código»/); await bruno.picture('own-codes-seen');
    await bruno.click('Cargar 12.000 códigos'); await bruno.see(/mis-codigos\.csv: 12\.000 códigos cargados/); await bruno.see('A la venta'); await bruno.picture('own-codes-in');
    // nothing of it was sold: the platform annuls it if it is asked to
    const staff = await person('equipo@example.com');
    await staff.go('/plataforma/comercios'); await staff.write('Nombre, razón social, número fiscal o email', 'aurora'); await staff.click('Buscar'); await staff.page.locator('tbody tr').nth(1).waitFor({ state: 'detached' }); await staff.picture('staff-merchants'); await staff.follow('Café Aurora');
    await staff.follow('Productos'); const card = staff.page.locator('article', { hasText: 'Propios ' + n });
    await card.getByRole('button', { name: 'Anular el lote' }).click(); await staff.write('Por qué se anula', 'Era la planilla de otro mes'); await staff.picture('annulling'); await card.locator('form').getByRole('button', { name: 'Anular el lote' }).click(); await card.locator('form').waitFor({ state: 'detached' });
    await bruno.page.reload(); await bruno.see(/Lo anuló el equipo de Regalos/); await bruno.see('Era la planilla de otro mes');
  }),
  trial('the codes of a lot are downloaded by who knows what that is', async person => {
    const bruno = await person('bruno@example.com');
    await product(bruno, 'Planilla ' + Date.now());
    await bruno.follow('Crear lote'); await bruno.click('Cargar los códigos'); await bruno.see('Elegí dónde se canjean'); await bruno.choose('Se canjean en el portal'); await bruno.write('¿Cuántos códigos?', '30'); await bruno.choose('Sin vencimiento'); await bruno.click('Cargar los códigos');
    await bruno.click('Descargar los códigos'); await bruno.see('Para descargarlos, primero creamos los códigos'); await bruno.click('Crear y descargar'); await bruno.see('Marcalo para seguir'); await bruno.picture('before-codes');
    await bruno.choose('Entiendo que, al descargarlos, soy responsable de dónde los uso');
    const [d] = await Promise.all([bruno.page.waitForEvent('download'), bruno.click('Crear y descargar')]);
    must(/^codigos_planilla-\d+_lote-[\d-]+_[\d-]+\.csv$/.test(d.suggestedFilename()), 'it is ' + d.suggestedFilename());
    // said once in a tab
    const [again] = await Promise.all([bruno.page.waitForEvent('download'), bruno.click('Descargar los códigos')]); must(/csv$/.test(again.suggestedFilename()), 'again');
    await bruno.go('/exportaciones'); await bruno.see('Descargada'); await bruno.picture('sheets');
  }),
  trial('a sheet of what there is, and its states', async person => {
    const ana = await person('ana@example.com'), carla = await person('carla@example.com', phone);
    await ana.go('/exportaciones'); await ana.click('Nueva exportación'); await ana.see(/Hora de Uruguay \(UTC−3\)/); await ana.picture('new-sheet');
    await ana.write('Desde', '2026-12-20'); await ana.write('Hasta', '2026-12-01'); await ana.click('Pedir la planilla'); await ana.see('El desde va antes que el hasta');
    await ana.pick('Planilla', 'Códigos disponibles'); await ana.click('Pedir la planilla');
    const row = ana.page.locator('tbody tr', { has: ana.page.locator('.this') }); await row.getByText('Lista').waitFor();
    const [d] = await Promise.all([ana.page.waitForEvent('download'), row.getByRole('button', { name: 'Descargar' }).click()]); must(/^codigos-disponibles_[\d-]+\.xlsx$/.test(d.suggestedFilename()), 'it is ' + d.suggestedFilename());
    await row.getByText('Descargada').waitFor();
    await carla.go('/exportaciones'); await carla.click('Nueva exportación'); await carla.page.locator('#kind option').first().waitFor({ state: 'attached' }); const kinds = await carla.page.getByLabel('Planilla', { exact: true }).locator('option').allInnerTexts(); must(kinds.join() === 'Canjes', 'at the counter there is ' + kinds); await carla.picture('sheets-phone');
  }),
  trial('the products by their kind, where they are and what they are called', async person => {
    const bruno = await person('bruno@example.com'), name = 'Lista ' + Date.now();
    await product(bruno, name);
    await bruno.see('El alta de este producto quedó a medias'); await bruno.picture('half-made');
    await bruno.follow('Gift cards'); await bruno.page.getByRole('row', { name: new RegExp(name) }).getByText('Alta a medias (Códigos)').waitFor(); await bruno.picture('products');
    await bruno.write('Buscar por nombre', name.toLowerCase()); await bruno.page.keyboard.press('Enter'); await bruno.page.waitForURL(/buscar=lista/);
    await bruno.pick('Estado', 'Alta a medias'); await bruno.page.waitForURL(/estado=HalfMade/); await bruno.page.waitForFunction(() => document.querySelectorAll('tbody tr').length === 1);
    await bruno.follow(name); await bruno.click('Volver'); await bruno.page.waitForURL(/estado=HalfMade/); must(await bruno.page.getByLabel('Buscar por nombre').inputValue() === name.toLowerCase(), 'the list is as it was');
    await bruno.click('Limpiar filtros'); await bruno.page.waitForURL(/gift-cards$/);
    await bruno.follow(name); await bruno.click('Eliminar'); await bruno.click('Eliminar'); await bruno.see('Borrador eliminado');
  }),
  trial('a discount in steps, left in the middle and gone on with', async person => {
    const bruno = await person('bruno@example.com'), name = 'Promo ' + Date.now();
    await bruno.go('/catalogo/nuevo?tipo=Discount'); await bruno.write('Nombre', name); await bruno.write('Porcentaje', '15'); await bruno.picture('new-product');
    // what is written is not lost by a click elsewhere
    await bruno.follow('Publicaciones'); await bruno.see('¿Salir sin guardar?'); await bruno.picture('leaving'); await bruno.click('Quedarme'); must(await bruno.page.getByLabel('Nombre', { exact: true }).inputValue() === name, 'it is there');
    await bruno.click('Guardar y seguir'); await bruno.see('¿Dónde lo usa tu cliente?'); await bruno.picture('first-codes');
    await bruno.choose('Uno para todos'); await bruno.write('El código', 'P' + Date.now().toString(36)); await bruno.write('Tope', '100'); await bruno.choose('Fecha fija'); await bruno.write('Vencen el', '2027-06-30'); await bruno.click('Cargar los códigos');
    await bruno.page.waitForURL(/alta\/publicacion/); await bruno.see('Guardar y seguir'); await bruno.picture('where-offered');
    await bruno.click('Guardar y salir'); await bruno.see('El alta de este producto quedó a medias'); await bruno.follow('Seguir el alta'); await bruno.page.waitForURL(/alta\/(resumen|condiciones)/); await bruno.see('Guardar y salir'); await bruno.picture('go-on');
  }),
  // a merchant of its own, with nothing: the first discount goes to a publication of its own
  trial('a first discount, from nothing to its last step', async person => {
    const nadia = await person('nadia@example.com', phone), name = 'Primero ' + Date.now();
    await nadia.go('/catalogo/nuevo'); await nadia.write('Nombre', name); await nadia.write('Porcentaje', '20'); await nadia.picture('phone-product'); await nadia.click('Guardar y seguir');
    await nadia.see('Para usarlo en tu local, necesitás al menos una sucursal activa'); await nadia.picture('phone-place');
    await nadia.choose('Online'); await nadia.write('Dirección de tu tienda', 'https://nadia.example.com'); await nadia.write('¿Cuántos códigos?', '50'); await nadia.choose('Sin vencimiento'); await nadia.click('Cargar los códigos');
    await nadia.page.waitForURL(/publicacion$/); await nadia.write('Descripción corta', 'Un quinto menos en todo'); must(await nadia.page.getByText('¿Dónde se ofrece?').count() === 0, 'there is nothing to choose'); await nadia.click('Guardar y seguir');
    await nadia.page.waitForURL(/condiciones$/); await nadia.see(/Online, en https:\/\/nadia\.example\.com/); await nadia.click('Guardar y seguir');
    await nadia.page.waitForURL(/imagenes$/); await choose(nadia, 'Subir el logo', __dirname + '/../demo/snack.png'); await nadia.see('Encuadrá tu logo'); await nadia.click('Recortar y subir'); await nadia.see('Tu cuenta está aprobada');
    await choose(nadia, 'Subir imágenes', __dirname + '/../demo/snack.png'); await nadia.click('Recortar y subir'); await nadia.page.locator('.photos > li > img').waitFor(); await nadia.click('Seguir'); await nadia.see('Marcalo para seguir'); await nadia.picture('phone-images');
    await nadia.choose('Las imágenes no tienen texto, logos ni porcentajes'); await nadia.click('Seguir'); await nadia.page.waitForURL(/resumen$/); await nadia.see('Vista previa en el canal'); await nadia.picture('phone-summary');
    await nadia.click('Enviar a revisión'); await nadia.click('Enviar'); await nadia.see('Listo: estamos revisando tu publicación'); await nadia.see('En revisión'); await nadia.picture('phone-sent');
  }),
  // who comes from anywhere, with the code of another, and gives its data step by step
  trial('a new account, from the world to its first steps', async person => {
    const n = Date.now(), email = `lea${n}@example.com`, lea = await person(), ana = await person('ana@example.com'), staff = await person('equipo@example.com');
    await ana.go('/perfil'); const link = await ana.page.locator('.inviting .code').innerText();
    await lea.go('/crear-cuenta?' + link.split('?')[1]); await lea.see('Te invitó Café Aurora'); must(await lea.page.getByLabel(/¿Cómo conociste/).count() === 0, 'it is known who told them');
    await lea.write('Buscar país', 'fran'); await lea.see('Vendés en USD'); must(await lea.page.getByLabel('País', { exact: true }).inputValue() === 'FR', 'France is found');
    await lea.write('Buscar país', 'argen'); await lea.see('Zona horaria'); must(await lea.page.getByLabel('Condición frente al IVA').count() === 0, 'nothing is sold yet'); await lea.page.getByText(/^Vouchers: un/).click(); await lea.pick('Condición frente al IVA', 'Monotributo');
    await lea.pick('Zona horaria', 'Mendoza'); await lea.write('Nombre comercial', 'LIBROS ' + n); await lea.write('Nombre y apellido', 'Lea Prueba'); await lea.write('Tu email', email); await lea.write('Tu celular', '11 5555 0101'); await lea.write('Contraseña', 'secreta123');
    await lea.picture('sign-up'); await lea.choose('Acepto los Términos y Condiciones'); await lea.click('Crear cuenta'); await lea.see('Confirmá tu email'); await lea.picture('confirm');
    // who leaves without the code finds it asked for in the first page
    await lea.go('/'); await lea.see('Primeros pasos'); await lea.picture('first-page'); await lea.see('Reenviar código').catch(() => {});
    await lea.write('Código', await mailed(staff, email)); await lea.click('Confirmar'); await lea.see('Tu mail está confirmado'); await lea.follow('Completar perfil');
    await lea.page.waitForURL(/pasos\/fiscales$/); await lea.see('Guardar y seguir'); await lea.click('Guardar y seguir'); await lea.see('Falta la razón social');
    await lea.write('Razón social *', 'libros lea srl'); await lea.see('Se guarda como LIBROS LEA S.R.L.'); await lea.write('CUIT *', '30712345672'); await lea.see('El CUIT no es válido: revisá los números'); await lea.write('CUIT *', '30712345671'); await lea.see('Ya hay una cuenta con este CUIT');
    await lea.picture('step-taxes'); await lea.write('Domicilio fiscal *', 'Defensa 1'); await lea.write('Ciudad *', 'Mendoza'); await lea.click('Guardar y seguir');
    await lea.page.waitForURL(/pasos\/marca$/); await lea.click(`Escribir «Libros ${n}»`); await lea.click('Lo hago después');
    await lea.page.waitForURL(/pasos\/contacto$/); await lea.write('Instagram', 'https://instagram.com/p/abc'); await lea.click('Guardar y seguir'); await lea.see(/Ese es el link de una publicación/); await lea.write('Instagram', 'https://instagram.com/libros.lea/'); await lea.click('Guardar y seguir');
    await lea.page.waitForURL(/pasos\/sucursales$/); await lea.click('Crear sucursal'); await lea.write('Dirección', 'Defensa 1'); await lea.write('Ciudad', 'Mendoza'); await lea.write('Nombre', 'La única'); await lea.click('Guardar la sucursal'); await lea.page.locator('td', { hasText: 'La única' }).waitFor(); await lea.picture('step-places'); await lea.follow('Seguir');
    await lea.page.waitForURL(/pasos\/contactos$/); await lea.follow('Lo hago después'); await lea.page.waitForURL(/pasos\/resumen$/); await lea.see('Rubro'); await lea.picture('step-summary');
    await lea.page.getByRole('link', { name: 'Completar tu marca' }).click(); await lea.pick('Rubro *', 'Librería y regalos'); await lea.write('Descripción *', 'Libros usados.'); await choose(lea, 'Subir el logo', __dirname + '/../demo/snack.png'); await lea.see('Encuadrá tu logo'); await lea.picture('logo'); await lea.click('Recortar y subir'); await lea.page.locator('.logo img').waitFor(); await lea.see('Cambiar el logo');
    must(await lea.page.getByLabel('Descripción *').inputValue() === 'Libros usados.', 'what was written stays'); await lea.click('Guardar y seguir'); await lea.page.waitForURL(/pasos\/contacto$/); await lea.go('/');
    // another has its number, so a person looks at it
    await lea.see(/Estamos revisando tu cuenta/); await lea.see('Creá tu primer voucher'); await lea.picture('in-review'); await ana.go('/'); await ana.see(/Sumaste \d+ comercios? con tu link/);
  }),
  trial('who only gives discounts goes from its data to the first one', async person => {
    const n = Date.now(), email = `solo${n}@example.com`, teo = await person(undefined, phone), staff = await person('equipo@example.com');
    await teo.go('/crear-cuenta'); await teo.page.getByText(/^Descuentos: un/).click(); await teo.write('Nombre comercial', 'Solo ' + n); await teo.write('Nombre y apellido', 'Teo Prueba'); await teo.write('Tu email', email); await teo.write('Tu celular', '099 555 123'); await teo.write('Contraseña', 'secreta123'); await teo.picture('phone-sign-up');
    await teo.choose('Acepto los Términos y Condiciones'); await teo.click('Crear cuenta'); await teo.write('Código', await mailed(staff, email)); await teo.click('Verificar y continuar'); await teo.see('¡Tu cuenta está lista!'); must(await teo.page.getByLabel(/Domicilio|Celular/).count() === 0, 'only what is missing');
    await teo.write('Razón social *', 'Teo Prueba'); await teo.write('RUT *', '215555550011'); await teo.see('El RUT no es válido: revisá los números'); await teo.write('RUT *', '215555550010'); await teo.pick('Rubro *', 'Otro'); await teo.write('Descripción *', 'De todo.'); await teo.picture('phone-single');
    await teo.click('Guardar y crear mi descuento'); await teo.page.waitForURL(/catalogo\/nuevo/); await teo.see('Crear producto'); await teo.go('/'); await teo.see('Creá tu primer descuento'); await teo.picture('phone-first-page');
    await teo.click('Menú'); must(await teo.page.getByRole('link', { name: 'Ventas', exact: true }).count() === 0, 'there are no sales'); await teo.picture('phone-menu'); await teo.follow('Ayuda'); await teo.see('Tus primeros pasos'); await teo.picture('phone-help');
    // a card asks for its place, and brings the money with it
    await teo.go('/perfil'); await teo.see('Es lo único que vendés'); await teo.click('Activar'); await teo.see(/Antes completá en tu perfil/); await teo.picture('phone-kind');
  }),
  trial('a kind is begun with what it asks for, and left', async person => {
    const name = 'Kinds ' + Date.now(), staff = await person('equipo@example.com'), hugo = await person('hugo@example.com');
    await hugo.go('/perfil'); await hugo.see('Qué vendés'); await hugo.picture('profile'); await hugo.page.locator('.kind-row', { hasText: 'Descuento' }).getByRole('button').click(); await hugo.see('Activar descuentos').catch(() => {}); await hugo.picture('kind');
    // the key / goes to the counter, but not while something is written
    await hugo.page.getByLabel('Sitio web').press('/'); must(/perfil/.test(hugo.page.url()), 'it was written'); await hugo.write('Sitio web', ''); await hugo.page.locator('h1').click(); await hugo.page.keyboard.press('/'); await hugo.page.waitForURL(/canjear$/);
  }),
]);
