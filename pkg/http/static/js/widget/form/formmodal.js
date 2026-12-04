//
export class FormModalWid {
    // {
    //   id: '#disk'
    // }
    constructor(props) {
        this.props = props;
        this.id = props.id;
        this.forms = `${this.id} form`;

        this.events = {
            submit: {
                func: function (e) {
                },
                data: undefined,
            }
        };
    }

    template() {
        return (`<not-implement/>`);
    }

    render() {
        this.view = $(this.template());
        this.view.find('label[for]').each(function () {
            let label = $(this);
            let targetId = (label.attr('for') || '').trim();
            if (!targetId) {
                return;
            }
            if (label.closest('.modal-content').find(`#${targetId}`).length > 0) {
                return;
            }
            let ctl = label.closest('.form-group').find('input,select,textarea').first();
            if (ctl.length > 0) {
                ctl.attr('id', targetId);
            }
        });
        this.view.find('input:not([autocomplete])').each(function () {
            let type = (this.type || "").toLowerCase();
            if (type === "password") {
                $(this).attr('autocomplete', 'current-password');
            } else {
                $(this).attr('autocomplete', 'off');
            }
        });
        this.view.find('textarea:not([autocomplete])').attr('autocomplete', 'off');
        this.container().html(this.view);
        this.decorateActions();
    }

    decorateActions() {
        const icon = (name) => $("<i>").addClass("bi " + name).attr("aria-hidden", "true");
        this.view.find("[name=cancel-btn]").each(function () {
            const button = $(this);
            if (button.find("i.bi").length === 0) {
                button.prepend(icon("bi-x-lg"));
            }
        });
        this.view.find("[name=finish-btn]").each(function () {
            const button = $(this);
            if (button.find("i.bi").length === 0) {
                button.prepend(icon("bi-check-lg"));
            }
        });
    }

    fetch() {
        console.log('not-implement')
    }

    submit() {
        if (this.events.submit.func) {
            this.events.submit.func({
                data: this.events.submit.data,
                form: $(this.forms).serializeArray(),
            });
        }
    }

    container() {
        return $(this.id);
    }

    onsubmit(data, func) {
        if (typeof data == "function") {
            this.events.submit.data = {};
            this.events.submit.func = data;
        } else {
            this.events.submit.data = data;
            this.events.submit.func = func;
        }
    }

    // Bootstrap 4.0 ignores modal('hide') while the open transition is still
    // running. Calling hide() during that window used to force the DOM closed
    // by hand, which left the plugin's internal _isShown flag set: the dialog
    // could not be opened again after cancelling it right after opening.
    // Defer the close to the shown event instead, so Bootstrap resets its own
    // state and the dialog stays reopenable.
    hide() {
        let container = this.container();
        if (!container || container.length === 0) {
            return;
        }
        let instance = container.data("bs.modal");
        if (instance && instance._isTransitioning) {
            // Only the opening transition needs to defer the close; a close
            // already in progress would never emit shown and would poison the
            // handler for the next open.
            if (instance._isShown) {
                container.one("shown.bs.modal.formmodal", function() {
                    container.modal("hide");
                });
            }
            return;
        }
        container.modal("hide");
    }

    loading() {
        let releaseFocus = (container) => {
            let root = container && container.length ? container[0] : null;
            let active = document.activeElement;
            if (active && root && root.contains(active) && typeof active.blur === "function") {
                active.blur();
            }
            if (root && typeof root.blur === "function") {
                root.blur();
            }
        };

        this.container().off('hidden.bs.modal.formmodal');
        this.container().on('hidden.bs.modal.formmodal', function() {
            // Move focus out of hidden modal for a11y.
            if (document.activeElement && typeof document.activeElement.blur === "function") {
                document.activeElement.blur();
            }
            if (document.body && typeof document.body.focus === "function") {
                document.body.focus();
            }
        });

        this.container().off('click.formmodal', '[name=finish-btn]');
        this.container().on('click.formmodal', '[name=finish-btn]', this, function(e) {
            e.preventDefault();
            e.stopPropagation();
            $(e.currentTarget).attr('type', 'button');
            releaseFocus(e.data.container());
            e.data.submit();
            e.data.hide();
        });
        this.container().off('click.formmodal', '[name=cancel-btn]');
        this.container().on('click.formmodal', '[name=cancel-btn]', this, function(e) {
            e.preventDefault();
            e.stopPropagation();
            $(e.currentTarget).attr('type', 'button');
            releaseFocus(e.data.container());
            e.data.hide();
        });
        $(this.forms).each(function (i, e) {
            $(e).on('submit', function (e) {
                return false;
            });
        });
    }

    compile(tmpl, data) {
        return template.compile(tmpl)(data);
    }
}
