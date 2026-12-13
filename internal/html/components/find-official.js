export function findOfficialByName(records, name) {
    const normalize = value => value.trim().replace(/\s+/g, " ").toLowerCase();
    const key = normalize(name);
    const matches = records.filter(record => normalize(record.firstName + " " + record.lastName) === key);
    if (matches.length > 1) throw new Error("More than one official has this name. Check the Officials page before continuing.");
    return matches[0];
}

export function openOfficialLookup({role, association, load, describe, eligible, select, update, create}) {
    const dialog = document.createElement("dialog");
    dialog.className = "catalog-editor official-lookup";
    dialog.setAttribute("aria-labelledby", "official-lookup-title");
    dialog.innerHTML = `
        <h2 id="official-lookup-title">Find or Add Official</h2>
        <p class="catalog-help" data-context></p>
        <form>
            <label>First and last name<input type="search" placeholder="Enter first and last name" required></label>
            <div class="catalog-actions">
                <button type="button" class="secondary" data-cancel>Cancel</button>
                <button type="submit">Find Official</button>
            </div>
        </form>
        <p class="catalog-error" role="status"></p>
        <section aria-live="polite" hidden>
            <h3 data-title></h3>
            <p data-name></p>
            <p class="catalog-help" data-description></p>
            <div class="catalog-actions">
                <button type="button" class="secondary" data-select></button>
                <button type="button" data-edit></button>
            </div>
        </section>`;
    const find = selector => dialog.querySelector(selector);
    const input = find("input");
    const form = find("form");
    const result = find("section");
    const status = find("[role=status]");
    const submit = find("[type=submit]");
    const choose = find("[data-select]");
    const edit = find("[data-edit]");
    let searching = false;

    find("[data-context]").textContent = [role, association].filter(Boolean).join(" · ");
    find("[data-cancel]").onclick = () => dialog.close();
    dialog.addEventListener("close", () => dialog.remove(), {once: true});
    input.oninput = () => {
        result.hidden = true;
        status.textContent = "";
    };
    form.onsubmit = async event => {
        event.preventDefault();
        if (searching) return;
        const name = input.value.trim().replace(/\s+/g, " ");
        const [firstName, ...rest] = name.split(" ");
        result.hidden = true;
        if (!firstName || !rest.length) {
            status.textContent = "Enter both a first and a last name.";
            input.focus();
            return;
        }
        searching = submit.disabled = input.readOnly = true;
        status.textContent = "Looking up official…";
        try {
            const record = findOfficialByName(await load(), name);
            if (!dialog.open) return;
            find("[data-title]").textContent = record ? "Official found" : "No match found";
            find("[data-name]").textContent = record ? record.firstName + " " + record.lastName : name;
            find("[data-description]").textContent = record
                ? "Associations: " + describe(record)
                : association ? "The new official will be linked to " + association + "." : "";
            choose.hidden = !record;
            if (record) {
                const override = !eligible(record);
                choose.textContent = override ? "Use for this game only" : "Select for this game";
                choose.onclick = () => { dialog.close(); select(record, override); };
            }
            edit.textContent = record ? "Update Official" : "Add Official";
            edit.onclick = () => {
                dialog.close();
                if (record) update(record);
                else create({firstName, lastName: rest.join(" ")});
            };
            status.textContent = "";
            result.hidden = false;
            edit.focus();
        } catch (error) {
            status.textContent = error.message;
        } finally {
            searching = submit.disabled = input.readOnly = false;
        }
    };
    document.body.append(dialog);
    dialog.showModal();
    input.focus();
}

export async function openWebOfficialFinder({association, objectID, role, select, create, update}) {
    const associations = await window.OfficialAssociations.load();
    const codesByID = new Map(associations.map(item => [item.objectId, item.id]));
    const eligible = person => !association || !person.associationIds.length || person.associationIds.includes(objectID);
    openOfficialLookup({
        role, association, eligible, create,
        async load() {
            const response = await fetch("/api/officialsDirectory", {cache: "no-store"});
            if (!response.ok || response.redirected) throw new Error("Unable to load officials.");
            const records = await response.json();
            return (records || []).map(record => ({
                officialId: String(record.Id || ""),
                name: record.FirstName + " " + record.LastName,
                firstName: record.FirstName,
                lastName: record.LastName,
                phone: record.Phone,
                email: record.Email,
                address: record.Address,
                version: record.version,
                associationIds: record.associationIds || []
            }));
        },
        describe: person => person.associationIds.map(id => codesByID.get(id) || "Unavailable association").join(", ") || "None",
        select,
        update(person) {
            update(person, associationIds => {
                const updated = {...person, associationIds};
                select(updated, !eligible(updated));
            });
        }
    });
}
