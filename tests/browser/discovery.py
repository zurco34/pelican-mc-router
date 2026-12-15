"""Exercise custom egg rules, per-node fallback and manual linking."""
import os
import sys
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

operator, viewer = sys.argv[1:]
with sync_playwright() as driver:
    browser = driver.chromium.launch()
    page = browser.new_page(viewport={"width":1280,"height":900})
    page.set_default_timeout(6000)
    errors=[]
    page.on("pageerror",lambda error:errors.append(str(error)))
    page.goto(viewer+"/dashboard/discovery")
    expect(page.locator("#discovery-settings")).to_have_count(0)
    expect(page.locator("#discovery-table")).to_contain_text("Custom Minecraft")
    expect(page.locator("#discovery-table")).to_contain_text("Egg lacks")
    page.goto(operator+"/dashboard/discovery")
    form=page.locator("#discovery-settings")
    form.locator('[name="egg_ids"]').fill("2")
    form.locator('[name="node_fallbacks"]').fill("2 = 192.0.2.50")
    form.get_by_role("button",name="Save rules",exact=True).click()
    expect(page.locator("#discovery-result")).to_contain_text("Rules saved")
    form.get_by_role("button",name="Run discovery",exact=True).click()
    expect(page.locator("#discovery-table")).to_contain_text("Explicit Minecraft egg ID")
    page.goto(operator+"/dashboard/servers/custom-uuid")
    expect(page.locator("main")).to_contain_text("192.0.2.50")
    # Register a duplicate destination. Preview must explain how to link it.
    page.goto(operator+"/dashboard/servers")
    page.locator("#open-server-editor").click()
    edit=page.locator("#server-form")
    expect(edit.locator("fieldset")).to_be_enabled()
    edit.locator('[name="name"]').fill("Linked custom")
    edit.locator('[name="backend_host"]').fill("192.0.2.50")
    edit.locator('[name="backend_port"]').fill("25568")
    edit.locator('[name="primary_hostname"]').fill("linked.example.test")
    edit.get_by_role("button",name="Preview routes",exact=True).click()
    expect(page.locator("#server-editor-result")).to_contain_text("duplicate")
    edit.locator('[name="linked_uuid"]').fill("custom-uuid")
    edit.get_by_role("button",name="Preview routes",exact=True).click()
    expect(page.locator("#apply-server-change")).to_be_enabled()
    page.on("dialog",lambda dialog:dialog.accept())
    page.locator("#apply-server-change").click()
    page.wait_for_url("**/dashboard/servers/manual-*")
    expect(page.locator("h1")).to_have_text("Linked custom")
    page.goto(operator+"/dashboard/discovery")
    expect(page.locator("#discovery-table")).to_contain_text("linked manual")
    for theme in ("light","dark"):
        page.locator("#theme-toggle").select_option(theme)
        if output:=os.environ.get("DISCOVERY_SCREENSHOTS"):
            Path(output).mkdir(parents=True,exist_ok=True)
            page.screenshot(path=str(Path(output)/("discovery-"+theme+".png")),full_page=True)
    if axe:=os.environ.get("DASHBOARD_AXE"):
        page.evaluate(Path(axe).read_text())
        violations=page.evaluate("""async () => (await axe.run(document, {
          runOnly: {type:'tag',values:['wcag2a','wcag2aa','wcag21aa','wcag22aa']}
        })).violations.map(v => [v.id,v.nodes.map(n=>n.target)])""")
        assert not violations,violations
    for width in (390,320):
        page.set_viewport_size({"width":width,"height":844})
        assert page.evaluate("document.documentElement.scrollWidth<=innerWidth")
    page.locator("#discovery-search").fill("no match")
    expect(page.locator("#discovery-table tbody tr:visible")).to_have_count(0)
    assert not errors,errors
    browser.close()
