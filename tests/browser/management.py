"""Exercise ordinary administration through the real configuration UI."""
import json
import os
import sys
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

bootstrap, operator, viewer, panel, webhook, secondary, secure_proxy = sys.argv[1:]


def insecure(origin):
    return origin.replace("127.0.0.1", "pmr-insecure.test")

def capture(page, name):
    page.evaluate("window.scrollTo(0, 0)")
    if axe := os.environ.get("DASHBOARD_AXE"):
        page.evaluate(Path(axe).read_text())
        violations = page.evaluate("""async () => (await axe.run(document, {
          runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21aa','wcag22aa']}
        })).violations.map(v=>[v.id,v.nodes.map(n=>n.target)])""")
        assert not violations, violations
    if output := os.environ.get("MANAGEMENT_SCREENSHOTS"):
        Path(output).mkdir(parents=True, exist_ok=True)
        page.screenshot(path=str(Path(output)/(name + ".png")), full_page=True)

with sync_playwright() as driver:
    browser = driver.chromium.launch(args=["--host-resolver-rules=MAP pmr-insecure.test 127.0.0.1", "--no-proxy-server"])
    page = browser.new_page(viewport={"width":1440,"height":1000})
    page.set_default_timeout(7000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.on("dialog", lambda dialog: dialog.accept())
    page.goto(insecure(bootstrap) + "/setup")
    assert not page.evaluate("window.isSecureContext")
    expect(page.locator('[name="bootstrap_token"]')).to_be_disabled()
    expect(page.locator("#credential-context-note")).to_be_visible()
    page.locator("#setup-next").click()
    expect(page.locator("#configuration-feedback")).to_contain_text("HTTPS or from a loopback")
    page.goto(bootstrap + "/setup")
    expect(page.locator("h1")).to_have_text("Initial setup")
    page.locator("#theme-toggle").select_option("dark")
    capture(page, "setup-dark")
    form = page.locator("#configuration-form")
    form.locator('[name="bootstrap_token"]').fill("fixture-bootstrap-value")
    page.locator("#setup-next").click()
    expect(page.get_by_role("heading", name="Administrator access")).to_be_visible()
    expect(page.locator("#setup-progress")).to_have_text("Step 2 of 5")
    page.locator("#setup-next").click()
    form.locator('[name="panel_url"]').fill(panel)
    form.locator('[name="pelican_api_key"]').fill("fixture-pelican-value")
    page.locator("#test-panel").click()
    expect(page.locator("#configuration-feedback")).to_have_text("Pelican connection succeeded.")
    page.locator("#setup-next").click()
    form.locator('[name="router_domain"]').fill("mc.example.test")
    page.locator("#test-backend").click()
    expect(page.locator("#configuration-feedback")).to_contain_text("readable")
    page.locator("#setup-next").click()
    form.get_by_role("button", name="Preview configuration", exact=True).click()
    expect(page.locator("#apply-configuration")).to_be_enabled()
    expect(page.locator("#configuration-preview")).to_contain_text("automatic.mc.example.test")
    page.locator("#apply-configuration").click()
    expect(page.locator("#setup-success")).to_be_visible()
    assert page.request.get(bootstrap + "/setup").status == 404
    assert page.request.post(bootstrap + "/api/v1/browser-setup", headers={"Authorization":"Bearer fixture-bootstrap-value","X-Pelican-MC-Router-CSRF":"1"}).status == 404
    insecure_page = browser.new_page()
    secure_page = browser.new_page(ignore_https_errors=True)
    for route, name in (("settings", "pelican_api_key"), ("pelican", "pelican_api_key"),
                        ("panels", "api_key"), ("dns", "token"), ("notifications", "endpoint")):
        for current, origin, enabled in ((insecure_page, insecure(operator), False), (secure_page, secure_proxy, True)):
            current.goto(origin + "/dashboard/" + route)
            if route == "panels":
                current.locator("#add-panel").click()
            assert current.evaluate("window.isSecureContext") == enabled
            credential = current.locator('[name="' + name + '"]').first
            if enabled:
                expect(credential).to_be_enabled()
            else:
                expect(credential).to_be_disabled()
                expect(current.locator("#credential-context-note")).to_be_visible()
    secure_page.goto(secure_proxy + "/dashboard/pelican")
    secure_page.locator('[name="pelican_api_key"]').fill("fixture-proxy-key")
    secure_page.locator("#test-panel").click()
    expect(secure_page.locator("#configuration-feedback")).to_have_text("Pelican connection succeeded.")
    secure_page.close()
    insecure_page.close()
    page.goto(operator + "/dashboard/pelican")
    expect(page.get_by_role("heading", name="Pelican connection", exact=True)).to_be_visible()
    expect(page.locator('[name="pelican_api_key"]')).to_have_value("")
    assert "fixture-pelican-value" not in page.content()
    page.goto(operator + "/dashboard/panels")
    expect(page.get_by_role("heading", name="Pelican Panels")).to_be_visible()
    page.get_by_role("button", name="Add panel").click()
    panel_form = page.locator("#panel-form")
    panel_form.locator('[name="panel_name"]').fill("Second panel")
    panel_form.locator('[name="url"]').fill(secondary)
    panel_form.locator('[name="api_key"]').fill("fixture-second-panel-key")
    panel_form.locator('[name="base_domain"]').fill("second.example.test")
    panel_form.get_by_role("button", name="Test connection").click()
    expect(page.locator("#panel-message")).to_contain_text("permissions verified")
    panel_form.get_by_role("button", name="Save panel").click()
    expect(page.get_by_role("row").filter(has_text="Second panel")).to_contain_text("complete")
    capture(page, "panels-dark")
    assert "fixture-second-panel-key" not in page.content()
    assert "fixture-second-panel-key" not in page.request.get(operator + "/api/v1/panels").text()
    assert page.request.put(viewer + "/api/v1/panels", headers={"X-Pelican-MC-Router-CSRF":"1"}, data={}).status == 403
    assert page.request.put(operator + "/api/v1/panels", data={}).status == 403
    page.goto(operator + "/dashboard/servers")
    page.locator("#inventory-panel").select_option(label="Second panel")
    expect(page.locator("#visible-count")).to_have_text("1 of 2 servers")
    expect(page.locator("table tbody tr:visible")).to_contain_text("automatic.second.example.test")
    page.goto(operator + "/dashboard/panels")
    page.get_by_role("button", name="Configure Second panel").click()
    expect(panel_form.locator('[name="api_key"]')).to_have_value("")
    panel_form.locator('[name="enabled"]').uncheck()
    panel_form.get_by_role("button", name="Save panel").click()
    expect(page.get_by_role("row").filter(has_text="Second panel")).to_contain_text("disabled")
    page.get_by_role("button", name="Configure Second panel").click()
    panel_form.get_by_role("button", name="Remove panel").click()
    expect(page.get_by_role("row").filter(has_text="Second panel")).to_have_count(0)
    assert page.request.get(viewer + "/status").status == 404
    page.goto(operator + "/dashboard/public-status")
    page.locator('#public-settings [name="enabled"]').check()
    page.locator('#public-settings [name="players"]').check()
    page.locator("#public-add").click()
    page.locator('#public-entries [name="server"]').select_option("auto-uuid")
    page.locator('#public-entries [name="public_name"]').fill("Community Minecraft")
    page.get_by_role("button", name="Save publication settings").click()
    expect(page.locator("#public-feedback")).to_contain_text("published")
    public = browser.new_page(viewport={"width":390,"height":844})
    public.goto(viewer + "/status")
    expect(public.locator("main")).to_contain_text("Community Minecraft")
    expect(public.locator("main")).to_contain_text("automatic.mc.example.test")
    expect(public.locator("main")).to_contain_text("4 / 20")
    expect(public.locator("main")).to_contain_text("1m50s")
    for private_value in ("auto-uuid", "Fixture Java", "192.0.2.3", "bootstrap_token", "/dashboard/"):
        assert private_value not in public.content()
    public.locator("#theme-toggle").select_option("dark")
    public.reload()
    assert public.locator("html").get_attribute("data-theme") == "dark"
    for width in (320,390,1440):
        public.set_viewport_size({"width":width,"height":844})
        assert public.evaluate("document.documentElement.scrollWidth <= innerWidth")
    if output := os.environ.get("MANAGEMENT_SCREENSHOTS"):
        public.screenshot(path=str(Path(output) / "public-status-dark.png"), full_page=True)
        public.set_viewport_size({"width":390,"height":844})
        public.locator("#theme-toggle").select_option("light")
        public.screenshot(path=str(Path(output) / "public-page-mobile.png"), full_page=True)
    public.close()
    page.locator('#public-settings [name="enabled"]').uncheck()
    page.get_by_role("button", name="Save publication settings").click()
    expect(page.locator("#public-feedback")).to_contain_text("disabled")
    assert page.request.get(viewer + "/status").status == 404
    page.goto(operator + "/dashboard/notifications")
    alert_form = page.locator('form[data-channel="http"]')
    alert_form.locator('[name="endpoint"]').fill(webhook)
    alert_form.locator('[name="enabled"]').check()
    alert_form.locator('[value="server_offline"]').check()
    alert_form.get_by_role("button", name="Save webhook").click()
    expect(alert_form.locator('[role="status"]')).to_have_text("Saved.")
    expect(alert_form.locator('[name="endpoint"]')).to_have_value("")
    alert_form.get_by_role("button", name="Send test").click()
    expect(alert_form.locator('[role="status"]')).to_contain_text("Test delivered")
    page.reload()
    expect(page.get_by_role("table")).to_contain_text("delivered")
    capture(page, "notifications-dark")
    assert webhook not in page.content()
    assert page.request.post(viewer + "/api/v1/notifications/http/test", headers={"X-Pelican-MC-Router-CSRF": "1"}).status == 403
    assert page.request.post(operator + "/api/v1/notifications/http/test").status == 403
    page.goto(operator + "/dashboard/dns")
    page.locator('#dns-form [name="token"]').fill("synthetic-cloudflare-token")
    page.locator("#dns-test").click()
    expect(page.locator("#dns-feedback")).to_have_text("Cloudflare connection succeeded.")
    page.locator("#dns-zones").select_option(label="example.test")
    page.locator('#dns-form [name="enabled"]').check()
    page.locator("#dns-add").click()
    record = page.locator(".dns-record")
    record.locator('[name="name"]').fill("play.example.test")
    record.locator('[name="content"]').fill("192.0.2.55")
    page.get_by_role("button", name="Preview records", exact=True).click()
    expect(page.locator("#dns-preview")).to_contain_text("create A play.example.test")
    page.locator("#dns-save").click()
    expect(page.locator("main")).to_contain_text("Synchronization pending")
    assert "synthetic-cloudflare-token" not in page.content()
    page.locator("#dns-sync").click()
    expect(page.locator("main")).to_contain_text("Synchronization matched")
    capture(page, "dns-dark")
    assert page.request.post(viewer + "/api/v1/dns/reconcile", headers={"X-Pelican-MC-Router-CSRF":"1"}).status == 403
    page.goto(operator + "/dashboard/settings")
    form = page.locator("#configuration-form")
    form.locator('[name="router_domain"]').fill("play.example.test")
    form.locator('[name="discovery_interval"]').fill("12")
    form.locator('[name="monitor_timeout"]').fill("700")
    form.locator('[name="monitor_workers"]').fill("3")
    form.locator('[name="expected_proxy_ips"]').fill("192.0.2.90")
    form.get_by_role("button", name="Preview configuration", exact=True).click()
    expect(page.locator("#apply-configuration")).to_be_enabled()
    page.locator("#apply-configuration").click()
    expect(page.locator("#configuration-feedback")).to_have_text("Configuration applied.")
    expect(page.locator("#configuration-state")).to_have_text("applied")
    expect(form.locator('[name="secret_name"]')).to_have_value("")
    # An open settings form must not overwrite an intervening server edit.
    edit_page = browser.new_page()
    edit_page.on("dialog", lambda dialog: dialog.accept())
    edit_page.goto(operator + "/dashboard/servers")
    edit_page.locator("#open-server-editor").click()
    edit = edit_page.locator("#server-form")
    edit.locator('[name="name"]').fill("Manual")
    edit.locator('[name="backend_host"]').fill("192.0.2.10")
    edit.locator('[name="backend_port"]').fill("25566")
    edit.locator('[name="primary_hostname"]').fill("manual.example.test")
    edit.locator('[name="aliases"]').fill("alias.example.test")
    edit.get_by_role("button", name="Preview routes", exact=True).click()
    expect(edit_page.locator("#apply-server-change")).to_be_enabled()
    edit_page.locator("#apply-server-change").click()
    edit_page.wait_for_url("**/dashboard/servers/manual-*")
    edit_page.close()
    form.get_by_role("button", name="Preview configuration", exact=True).click()
    expect(page.locator("#configuration-feedback")).to_contain_text("changed")
    expect(page.locator("#apply-configuration")).to_be_disabled()
    page.reload()
    with page.expect_download() as download:
        page.get_by_role("link", name="Export configuration", exact=True).click()
    text = Path(download.value.path()).read_text()
    exported = json.loads(text)
    for sensitive in ("fixture-pelican-value", "mounted-pelican-fixture", "pelican_secret_name", "api_key"):
        assert sensitive not in text
    assert len(exported["servers"]) == 1
    imported = json.loads(text)
    imported["router_domain"] = "restored.example.test"
    imported["options"]["discovery_interval_seconds"] = 14
    page.locator("#configuration-import").set_input_files({"name":"configuration.json","mimeType":"application/json","buffer":json.dumps(imported).encode()})
    expect(page.locator("#configuration-feedback")).to_contain_text("Import loaded")
    page.locator("#configuration-form").get_by_role("button", name="Preview configuration", exact=True).click()
    expect(page.locator("#configuration-preview")).to_contain_text("manual.example.test")
    expect(page.locator("#configuration-preview")).to_contain_text("automatic.restored.example.test")
    page.locator("#apply-configuration").click()
    expect(page.locator("#configuration-feedback")).to_have_text("Configuration applied.")
    # Unknown credential fields must be rejected without a mutation.
    invalid = {**imported, "api_key":"must-not-be-accepted"}
    page.locator("#configuration-import").set_input_files({"name":"invalid.json","mimeType":"application/json","buffer":json.dumps(invalid).encode()})
    expect(page.locator("#configuration-feedback")).to_contain_text("Import loaded")
    page.locator("#configuration-form").get_by_role("button", name="Preview configuration", exact=True).click()
    expect(page.locator("#configuration-feedback")).to_contain_text("invalid configuration document")
    page.reload()
    page.locator('[name="panel_url"]').fill("http://169.254.169.254/latest")
    page.locator("#test-panel").click()
    expect(page.locator("#configuration-feedback")).to_contain_text("endpoint denied")
    page.reload()
    for theme in ("light", "dark"):
        page.locator("#theme-toggle").select_option(theme)
        capture(page, "settings-" + theme)
    page.set_viewport_size({"width":390,"height":844})
    for route, title in (("panels", "Pelican Panels"), ("notifications", "Notifications"),
                         ("dns", "DNS management"), ("public-status", "Public status"),
                         ("settings", "Settings")):
        page.goto(operator + "/dashboard/" + route)
        expect(page.locator("h1")).to_have_text(title)
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
        expect(page.locator("#nav-toggle")).to_have_attribute("aria-expanded", "false")
        capture(page, route + "-mobile")
    page.locator("#nav-toggle").click()
    nav = page.get_by_role("navigation", name="Management")
    expect(nav.get_by_role("group", name="Administration")).to_be_visible()
    nav.get_by_role("link", name="Public status", exact=True).focus()
    page.keyboard.press("Escape")
    expect(page.locator("#nav-toggle")).to_be_focused()
    expect(page.locator("#nav-toggle")).to_have_attribute("aria-expanded", "false")
    page.set_viewport_size({"width":1440,"height":1000})
    for route, title in (("activity","Activity"),("about","About Pelican MC Router")):
        page.get_by_role("link", name=route.title(), exact=True).focus()
        page.keyboard.press("Enter")
        expect(page.locator("h1")).to_have_text(title)
        if route == "activity":
            expect(page.locator('[data-activity="configuration"]')).to_contain_text("applied")
            page.locator("#activity-filter").select_option("configuration")
            expect(page.locator('[data-activity="reconciliation"]')).to_be_hidden()
        capture(page, route + "-dark")
    for route in ("settings","activity","about"):
        page.goto(viewer + "/dashboard/" + route)
        expect(page.locator("#configuration-form")).to_have_count(0)
        for width in (390,320):
            page.set_viewport_size({"width":width,"height":844})
            assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert not errors, errors
    browser.close()
