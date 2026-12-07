import {I18N} from "../../lib/i18n.js";

export function renderTableActions(actions) {
    const items = actions.map(({id, label, icon, divider}, index) => `
        ${divider ? '<div class="dropdown-divider"></div>' : ""}
        <a ${id ? `id="${id}"` : ""} class="dropdown-item" href="javascript:void(0)" data-table-action="${index}">
            <i class="bi ${icon}" aria-hidden="true"></i>${I18N.i(label)}
        </a>`).join("");
    return `
        <div class="dropdown d-inline-block" data-table-actions>
            <button id="more" type="button" class="btn btn-outline-dark btn-sm dropdown-toggle"
                    data-toggle="dropdown" data-boundary="viewport" aria-haspopup="true" aria-expanded="false" disabled>
                <i class="bi bi-three-dots" aria-hidden="true"></i>${I18N.i("actions")}
            </button>
            <div name="btn-more" class="dropdown-menu" aria-labelledby="more">${items}</div>
        </div>`;
}
