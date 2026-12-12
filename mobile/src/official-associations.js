export function eligibleOfficial(official, association, associations) {
    if (!association || !official?.associationIds?.length) return true;
    const objectId = associations.find(item => item.id === association)?.objectId;
    return official.associationIds.includes(objectId);
}

export function officialAssociationPicker(associations, selected = [], required = "") {
    const details = document.createElement("details");
    const summary = document.createElement("summary");
    const group = document.createElement("fieldset");
    const legend = document.createElement("legend");
    legend.textContent = "Associations";
    group.append(legend);
    details.append(summary, group);

    function checkbox(text) {
        const label = document.createElement("label");
        const input = document.createElement("input");
        input.type = "checkbox";
        input.className = "apply-field";
        label.append(input, text);
        group.append(label);
        return input;
    }

    const none = checkbox("None");
    const options = associations.filter(item => item.objectId).map(item => {
        const input = checkbox(item.id);
        input.value = item.objectId;
        input.checked = item.objectId === required || selected.includes(item.objectId);
        return input;
    });
    function setDisabled(busy) {
        none.disabled = busy || !!required;
        for (const option of options) option.disabled = busy || option.value === required;
    }
    function values() {
        return options.filter(option => option.checked).map(option => option.value);
    }
    function refresh() {
        const count = values().length;
        none.checked = count === 0;
        summary.textContent = "Associations — " + (count ? count + " selected" : "None");
    }
    group.addEventListener("change", event => {
        if (event.target === none && none.checked) {
            for (const option of options) if (!option.disabled) option.checked = false;
        }
        refresh();
    });
    setDisabled(false);
    refresh();
    return {element: details, values, setDisabled};
}
