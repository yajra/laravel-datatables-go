import { mountDataTable } from '/vendor/datatables/datatables.js';

const element = document.querySelector('#users');
const status = document.querySelector('#status');
const options = JSON.parse(document.querySelector('#options').textContent);
const controls = document.querySelector('#editor-actions');
const headers = { 'X-CSRF-TOKEN': document.querySelector('meta[name="csrf-token"]').content };
options.ajax.headers = headers;

function preview(id) {
    if (!id || !/^editor\/[a-zA-Z0-9]{40}\.(png|jpe?g|pdf)$/.test(id)) return '—';
    const link = document.createElement('a');
    link.href = '/storage/' + id;
    link.target = '_blank';
    link.rel = 'noopener';
    if (id.endsWith('.pdf')) {
        link.textContent = 'View PDF';
    } else {
        const image = document.createElement('img');
        image.src = link.href;
        image.alt = 'View attached image';
        image.className = 'attachment';
        link.append(image);
    }
    return link.outerHTML;
}

function mountEditor() {
    const editor = new DataTable.Editor({
        table: '#users',
        idSrc: 'id',
        ajax: { url: '/editor', type: 'POST', headers },
        fields: [
            { label: 'Name', name: 'name' },
            { label: 'Team', name: 'team' },
            {
                label: 'Attachment', name: 'attachment', type: 'upload',
                attr: { accept: 'image/png,image/jpeg,application/pdf' },
                display: preview, noFileText: 'No attachment', clearText: 'Clear attachment',
                fieldInfo: 'PNG, JPEG or PDF, up to 2 MiB.',
            },
        ],
    });
    const selectedRows = () => [...element.querySelectorAll('tbody input:checked')].map(input => input.closest('tr'));
    const table = mountDataTable(element, {
        ...options,
        rowId: 'id',
        createdRow(row, data) {
            const box = document.createElement('input');
            box.type = 'checkbox';
            box.setAttribute('aria-label', 'Select ' + data.name);
            row.cells[0].prepend(box, ' ');
        },
    }, { editor, selectedRows });
    const actions = table.table().container().querySelector('.dt-go-buttons');
    controls.insertBefore(actions, document.querySelector('#remove') ?? document.querySelector('#count'));
    controls.hidden = false;
    if (controls.dataset.trash !== 'true') {
        const edit = document.querySelector('#edit');
        const remove = document.querySelector('#remove');
        const update = () => { edit.disabled = remove.disabled = !selectedRows().length; };
        element.addEventListener('change', update);
        table.on('draw', update);
        document.querySelector('#create').onclick = () => editor.create({ title: 'Create user', buttons: 'Create' });
        edit.onclick = () => editor.edit(selectedRows(), { title: 'Edit users', buttons: 'Save' });
        remove.onclick = () => editor.remove(selectedRows(), {
            title: 'Move to trash', message: 'Move the selected users to trash?', buttons: 'Move to trash',
        });
        element.addEventListener('dblclick', event => {
            const cell = event.target.closest('tbody td');
            if (cell && [1, 2].includes(cell.cellIndex)) editor.inline(cell, { onBlur: 'submit' });
        });
    }
    document.querySelector('#count').onclick = async () => {
        try {
            const res = await fetch('/editor', {
                method: 'POST', headers: { ...headers, Accept: 'application/json' },
                body: new URLSearchParams({ action: 'countUsers' }),
            });
            const count = await res.json();
            if (!res.ok || !Number.isInteger(count)) throw new Error();
            status.textContent = 'Active users: ' + count;
        } catch {
            status.textContent = 'Could not count users. Try again.';
        }
    };
    return table;
}

function mount() {
    const attachment = options.columns.find(c => c.data === 'attachment');
    if (attachment) attachment.render = (id, type) => type === 'display' ? preview(id) : id;
    if (controls && window.DataTable?.Editor) return mountEditor();
    if (controls) status.textContent = 'Editor could not load. Verify the licensed files and refresh.';
    return mountDataTable(element, options);
}

try {
    DataTable.ext.errMode = 'none';
    mount().on('dt-error', () => {
        status.textContent = 'Could not load rows. Refresh the page to try again.';
    });
} catch (error) {
    status.textContent = 'The table could not load. Check your connection and refresh the page.';
    console.error(error);
}

document.querySelector('#copy').onclick = async () => {
    const code = document.querySelector('pre code');
    const message = document.querySelector('#copied');
    try {
        await navigator.clipboard.writeText(code.textContent);
        message.textContent = 'Copied.';
    } catch {
        window.getSelection().selectAllChildren(code);
        message.textContent = 'Use your browser’s Copy command.';
    }
};
