// Mounts DataTables with options serialized by HTMLBuilder.
const editorButtons = ['duplicate', 'duplicateSingle', 'restore', 'forceDelete', 'forceDeleteSingle'];

export function mountDataTable(element, { buttons, ...options }, {
    editor,
    selectedRows = table => table.select ? table.rows({ selected: true }).nodes().toArray() : [],
} = {}) {
    buttons = buttons?.filter(button => editor || !editorButtons.includes(button.kind));
    if (!buttons?.length) {
        return new DataTable(element, options);
    }

    const controls = document.createElement('div');
    controls.className = 'dt-go-buttons';
    controls.setAttribute('role', 'group');
    controls.setAttribute('aria-label', 'Table actions');

    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    const table = new DataTable(element, {
        ...options,
        layout: { ...options.layout, top2Start: controls }
    });

    for (const button of buttons) {
        const control = document.createElement('button');
        control.type = 'button';
        control.textContent = button.text;
        if (editorButtons.includes(button.kind)) {
            const update = () => {
                const count = selectedRows(table).length;
                control.disabled = button.kind.endsWith('Single') ? count !== 1 : count === 0;
            };
            element.addEventListener('change', update);
            table.on('select deselect draw', update);
            table.on('destroy', () => element.removeEventListener('change', update));
            update();
        }
        control.addEventListener('click', async () => {
            status.textContent = '';
            switch (button.kind) {
                case 'duplicateSingle':
                case 'duplicate':
                    editor.edit(selectedRows(table), { title: 'Duplicate selected rows', buttons: 'Create copies' }).mode('create');
                    break;
                case 'restore':
                case 'forceDeleteSingle':
                case 'forceDelete':
                    editor.remove(selectedRows(table), {
                        title: button.text,
                        message: button.kind === 'restore' ? 'Restore the selected rows?' : 'Permanently delete the selected rows?',
                        buttons: [
                            { text: 'Cancel', action() { this.close(); } },
                            { text: button.text, action() { this.submit(null, null, data => { data.action = button.kind === 'restore' ? 'restore' : 'forceDelete'; }); } },
                        ],
                    });
                    break;
                case 'reload':
                    table.ajax.reload(null, false);
                    break;
                case 'reset':
                    table.search('');
                    table.columns().search('');
                    table.draw();
                    break;
                case 'csv':
                    control.disabled = true;
                    status.textContent = 'Preparing CSV…';
                    try {
                        await downloadCsv(table, options, button);
                        status.textContent = 'CSV downloaded.';
                    } catch (error) {
                        status.textContent = error.message;
                    } finally {
                        control.disabled = false;
                    }
                    break;
            }
        });
        controls.append(control);
    }
    controls.append(status);
    return table;
}

function addParams(query, params, prefix = '') {
    for (const [key, value] of Object.entries(params)) {
        const name = prefix ? `${prefix}[${key}]` : key;
        if (value !== null && typeof value === 'object') {
            addParams(query, value, name);
        } else if (value != null) {
            query.set(name, value);
        }
    }
}

async function downloadCsv(table, options, button) {
    if (options.serverSide) {
        const url = new URL(table.ajax.url(), document.baseURI);
        const post = options.ajax?.type === 'POST';
        const params = post ? new URLSearchParams() : url.searchParams;
        addParams(params, tableParams(table));
        params.set('action', 'csv');
        const response = await fetch(url, {
            method: post ? 'POST' : 'GET',
            headers: { ...options.ajax?.headers, Accept: 'text/csv' },
            body: post ? params : undefined,
        });
        if (!response.ok || !response.headers.get('content-type')?.startsWith('text/csv')) {
            throw new Error('CSV export failed. Try again.');
        }
        download(await response.blob(), button.filename);
        return;
    }

    const rows = table.rows({ search: 'applied', order: 'applied' }).data().toArray();
    const columns = options.columns
        .map((column, index) => ({ column, index }))
        .filter(({ column, index }) => column.exportable && table.column(index).visible());
    if (!columns.length) {
        throw new Error('There are no visible columns to export.');
    }

    const headers = columns.map(({ index }) => table.column(index).header().textContent.trim());
    const getters = columns.map(({ column }) => DataTable.util.get(column.data));
    const csv = [
        headers.map(csvField).join(','),
        ...rows.map(row => getters.map(get => csvField(get(row))).join(','))
    ].join('\r\n');
    download(new Blob(['\uFEFF', csv, '\r\n'], { type: 'text/csv;charset=utf-8' }), button.filename);
}

function tableParams(table) {
    const params = table.ajax.params();
    if (!params) {
        throw new Error('Wait for the table to load before exporting.');
    }
    return params;
}

function download(blob, filename) {
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function csvField(value) {
    let text = String(value ?? '');
    // Keep spreadsheet applications from interpreting text cells as formulas.
    if (typeof value === 'string' && /^(?:\s*[=+\-@＝＋－＠]|[\t\r\n])/u.test(text)) {
        text = "'" + text;
    }
    return '"' + text.replaceAll('"', '""') + '"';
}
