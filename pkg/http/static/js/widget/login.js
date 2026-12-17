import {I18N} from "../lib/i18n.js";
import {Widget} from "./widget.js";
import {Location} from "../lib/location.js";

// API tokens use this prefix (service.TokenPlainPrefix); a cheap client-side
// check gives the user instant feedback instead of a full page reload.
const TOKEN_PREFIX = "lst_";


export class LoginWid extends Widget {
    // {
    //   parent: "#container"
    // }
    constructor(props) {
        super(props);
        this.props = props;
        this.parent = props.parent;
        this.mode = "password";
        if (props.alias) {
            this._alias = props.alias;
        }
        this.brand = props.brand || "LightStar";
        this.brandLogo = props.brandLogo || "/static/images/lightstar.svg";
        this.brandURL = props.brandURL || "https://github.com/danieldin95/lightstars";
        this.brandDesc = props.brandDesc || I18N.i("a simple and small platform to manage your cloud");
        this.user = $.cookie(props.userCookie || 'user');
        if (!this.user) {
            this.user = ""
        }
        this.refresh();
        this.loading();
    }

    refresh() {
        this.title(I18N.i('login'));
        $(this.parent).html(this.render({}));
    }

    loading() {
        let parent = $(this.parent);
        parent.find('[data-login-mode]').off('click.login').on('click.login', (e) => {
            this.setMode($(e.currentTarget).attr('data-login-mode'));
        });
        parent.find('#password-app').off('click.login').on('click.login', function (e) {
            let current = parent.find('#password').attr('type');
            if ( current === 'password') {
                parent.find('#password-app i').addClass('bi-eye-slash');
                parent.find('#password-app i').removeClass('bi-eye');
                parent.find('#password').attr('type', 'text');
            } else {
                parent.find('#password-app i').addClass('bi-eye');
                parent.find('#password-app i').removeClass('bi-eye-slash');
                parent.find('#password').attr('type', 'password');
            }
            parent.find('#password').focus();
        });
        parent.find('#name-app').off('click.login').on('click.login', function (e) {
            parent.find('#name').focus();
        });
        parent.find('#token').off('input.login').on('input.login', () => this.clearError());
        parent.find('form').off('submit.login').on('submit.login', (e) => this.submit(e));
        this.setMode(this.mode);
    }

    // Switch between username/password and API-token login. Fields of the
    // hidden pane are disabled so only the visible credentials are posted.
    setMode(mode) {
        mode = mode === "token" ? "token" : "password";
        this.mode = mode;
        let parent = $(this.parent);
        parent.find('[data-login-mode]').each((index, element) => {
            let button = $(element);
            let active = button.attr('data-login-mode') === mode;
            button.toggleClass('active', active).attr('aria-pressed', active ? "true" : "false");
        });
        parent.find('[data-login-pane]').each((index, element) => {
            let pane = $(element);
            pane.toggleClass('d-none', pane.attr('data-login-pane') !== mode);
        });
        parent.find('[data-login-pane="password"] input').prop('disabled', mode !== "password");
        parent.find('[data-login-pane="token"] input').prop('disabled', mode !== "token");
        this.clearError();
        parent.find(mode === "token" ? '#token' : '#name').trigger('focus');
    }

    submit(e) {
        if (this.mode !== "token") {
            return true;
        }
        let token = ($(this.parent).find('#token').val() || "").trim();
        if (!token) {
            e.preventDefault();
            this.showError(I18N.i("token required"));
            return false;
        }
        if (token.indexOf(TOKEN_PREFIX) !== 0) {
            e.preventDefault();
            this.showError(I18N.i("invalid token"));
            return false;
        }
        return true;
    }

    showError(message) {
        let parent = $(this.parent);
        parent.find('#login-error').text(message || "").removeClass('d-none');
        parent.find(this.mode === "token" ? '#token' : '#name').trigger('focus');
    }

    clearError() {
        $(this.parent).find('#login-error').addClass('d-none').text("");
    }

    next() {
        let page = Location.get();
        let query = Location.query();
        return page + "?" + query;
    }

    render(v) {
        const brand = this.brand;
        const brandLogo = this.brandLogo;
        const brandURL = this.brandURL;
        const brandDesc = this.brandDesc;
        return this.compile(`
        <form action="" method="post">
        <input type="text" class="d-none" name="next" value="${this.next()}"/>
        <div class="card login">
            <div class="card-header">
                <div class="row">
                    <div class="col-12">
                        <img src="${brandLogo}" alt="${brand}">
                        <span style="color: #ffffff;">
                            <strong><a href="${brandURL}">${brand}</a></strong>
                        </span>
                        <br/>
                        <span style="color: #ced4da">
                            <small>${brandDesc}</small>
                        </span>
                    </div>
                </div>
            </div>
            <div class="card-body">
                <div class="btn-group btn-group-toggle d-flex mb-3" role="group" aria-label="{{'login' | i}}">
                    <button type="button" class="btn btn-outline-info btn-sm active"
                            data-login-mode="password" aria-pressed="true">
                        <i class="bi bi-shield-lock" aria-hidden="true"></i>{{'login with password' | i}}
                    </button>
                    <button type="button" class="btn btn-outline-info btn-sm"
                            data-login-mode="token" aria-pressed="false">
                        <i class="bi bi-key" aria-hidden="true"></i>{{'login with token' | i}}
                    </button>
                </div>
                <div id="login-error" class="alert alert-danger d-none py-2" role="alert"></div>
                <div data-login-pane="password">
                    <div class="form-group row">
                        <label for="name" class="col-12 col-form-label-sm">{{'username' | i}}</label>
                        <div class="col-12">
                            <div class="input-group">
                                <input type="text" class="form-control form-control-sm" id="name" name="name" value="${this.user}"/>
                            </div>
                        </div>
                    </div>
                    <div class="form-group row">
                        <label for="password" class="col-12 col-form-label-sm">{{'password' | i}}</label>
                        <div class="col-12">
                            <div class="input-group">
                                <input type="password" class="form-control form-control-sm" id="password" name="password" value=""/>
                            </div>
                        </div>
                    </div>
                </div>
                <div data-login-pane="token" class="d-none">
                    <div class="form-group row">
                        <label for="token" class="col-12 col-form-label-sm">{{'access token' | i}}</label>
                        <div class="col-12">
                            <div class="input-group">
                                <input type="password" class="form-control form-control-sm" id="token" name="token"
                                       value="" autocomplete="off" placeholder="lst_..."/>
                            </div>
                            <small class="form-text text-muted">{{'token login hint' | i}}</small>
                        </div>
                    </div>
                </div>
            </div>
            <div class="card-footer d-flex justify-content-end">
                <button id="submit" class="btn btn-outline-success btn-sm mr-0">
                    <i class="bi bi-box-arrow-in-right" aria-hidden="true"></i>{{ 'login' | i}}
                </button>
            </div>
        </div>
        </form>`, v)
    }
}
