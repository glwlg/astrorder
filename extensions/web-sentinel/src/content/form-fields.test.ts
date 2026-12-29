import { afterEach, describe, expect, it } from 'vitest'
import {
  buildStableFormSelector,
  discoverInteractiveFormFields,
  findDropdownElementByLabel,
  inferDropdownLabel,
  isDropdownRequired,
} from './form-fields'

afterEach(() => {
  document.body.innerHTML = ''
})

describe('Web Sentinel Interactive Dropdown Discovery (form-fields)', () => {
  it('discovers Weaver E9 / AntD stacked-label dropdown with required "*" and lazy portal options, then closes popup cleanly', async () => {
    document.body.innerHTML = `
      <div class="wf-field-block">
        <div class="wf-label">影响范围 <span class="help-badge">?</span></div>
        <div class="wf-control-row">
          <div id="field16025" class="wea-select">
            <div class="ant-select">
              <div class="ant-select-selection" role="combobox">
                <div class="ant-select-selection__rendered"></div>
              </div>
            </div>
          </div>
          <span class="req-star" style="color: red">*</span>
        </div>
      </div>
    `

    // Simulate AntD v3 lazy portal appended to document.body when trigger is clicked,
    // and hidden via .ant-select-dropdown-hidden when Escape is pressed.
    let portalEl: HTMLDivElement | null = null
    const trigger = document.querySelector('.ant-select-selection') as HTMLElement
    trigger.addEventListener('click', () => {
      if (!portalEl) {
        portalEl = document.createElement('div')
        portalEl.className = 'ant-select-dropdown'
        portalEl.innerHTML = `
          <ul role="listbox">
            <li role="option" class="ant-select-dropdown-menu-item">&nbsp;</li>
            <li role="option" class="ant-select-dropdown-menu-item">一级</li>
            <li role="option" class="ant-select-dropdown-menu-item">二级</li>
            <li role="option" class="ant-select-dropdown-menu-item">三级</li>
            <li role="option" class="ant-select-dropdown-menu-item">紧急</li>
          </ul>
        `
        document.body.appendChild(portalEl)
      } else {
        portalEl.classList.remove('ant-select-dropdown-hidden')
      }
    })
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && portalEl) {
        portalEl.classList.add('ant-select-dropdown-hidden')
      }
    })

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toMatchObject({
      key: '影响范围',
      label: '影响范围',
      kind: 'select',
      selector: '#field16025',
      required: true,
      options: ['一级', '二级', '三级', '紧急'],
    })
    expect(fields[0].current_value).toBeUndefined()
    // Popup must be closed after discovery probe
    expect(portalEl?.classList.contains('ant-select-dropdown-hidden')).toBe(true)

    // Label fallback finds the exact dropdown even if selector shifts
    const byLabel = findDropdownElementByLabel('影响范围', document)
    expect(byLabel?.id).toBe('field16025')
  })

  it('extracts native <select> in 2-col OA table while skipping disabled selects and pagination selects', async () => {
    document.body.innerHTML = `
      <table>
        <tbody>
          <tr>
            <td>风险等级：</td>
            <td>
              <select name="risk_level" required>
                <option value="">请选择</option>
                <option value="low">低风险</option>
                <option value="mid" selected>中风险</option>
                <option value="high">高风险</option>
              </select>
            </td>
          </tr>
          <tr>
            <td>只读状态</td>
            <td>
              <select name="readonly_status" disabled>
                <option value="a">已审批</option>
                <option value="b">草稿</option>
              </select>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="table-footer">
        <label for="page-size-sel">每页</label>
        <select id="page-size-sel">
          <option value="10">10 条/页</option>
          <option value="20">20 条/页</option>
          <option value="50">50 条/页</option>
        </select>
      </div>
      <div class="ant-pagination">
        <select aria-label="分页大小">
          <option>10 / page</option>
          <option>20 / page</option>
        </select>
      </div>
    `

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toEqual({
      key: '风险等级',
      label: '风险等级',
      kind: 'select',
      selector: 'select[name="risk_level"]',
      options: ['低风险', '中风险', '高风险'],
      current_value: '中风险',
      required: true,
    })

    const selEl = document.querySelector('select[name="risk_level"]')!
    expect(inferDropdownLabel(selEl)).toBe('风险等级')
    expect(isDropdownRequired(selEl)).toBe(true)
    expect(buildStableFormSelector(selEl)).toBe('select[name="risk_level"]')
  })

  it('ignores hidden prior AntD portals when probing a second custom dropdown', async () => {
    document.body.innerHTML = `
      <div class="ant-select-dropdown ant-select-dropdown-hidden">
        <ul>
          <li role="option" class="ant-select-dropdown-menu-item">陈旧选项A</li>
          <li role="option" class="ant-select-dropdown-menu-item">陈旧选项B</li>
        </ul>
      </div>
      <div class="ant-form-item">
        <div class="ant-form-item-label"><label>变更类型</label></div>
        <div class="ant-select" data-fieldmark="change_type">
          <div class="ant-select-selector" role="combobox">
            <span class="ant-select-selection-item">常规变更</span>
          </div>
        </div>
      </div>
    `

    const trigger = document.querySelector('.ant-select-selector') as HTMLElement
    trigger.addEventListener('click', () => {
      const popup = document.createElement('div')
      popup.className = 'ant-select-dropdown fresh-popup'
      popup.innerHTML = `
        <div role="option" class="ant-select-item-option">常规变更</div>
        <div role="option" class="ant-select-item-option">紧急变更</div>
      `
      document.body.appendChild(popup)
    })

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toEqual({
      key: '变更类型',
      label: '变更类型',
      kind: 'select',
      selector: '[data-fieldmark="change_type"]',
      options: ['常规变更', '紧急变更'],
      current_value: '常规变更',
    })
  })

  it('extracts options in <100ms even when AntD enter animation is frozen at opacity:0 in a background tab, skips wea-browser & CKEditor, and handles Weaver Excel colSpan + spacer rows', async () => {
    document.body.innerHTML = `
      <div class="cke">
        <div class="cke_top">
          <div class="ant-select" aria-label="字体"><div class="ant-select-selection" role="combobox"></div></div>
        </div>
      </div>
      <table class="excelMainTable">
        <tbody>
          <tr>
            <td>发起人</td>
            <td>
              <div class="wea-browser">
                <div class="ant-select ant-select-combobox">
                  <div class="ant-select-selection" role="combobox"></div>
                </div>
              </div>
            </td>
          </tr>
          <tr>
            <td colspan="2">
              影响范围
              <span class="help-badge">?</span>
              <span class="wf-tip-content" style="display:none">这是一段超过二十八个字符的隐藏帮助提示说明不应该干扰字段标题识别</span>
            </td>
          </tr>
          <tr class="spacer-row"><td colspan="2"></td></tr>
          <tr>
            <td colspan="2">
              <div id="field16025" class="wea-select">
                <div class="ant-select ant-select-enabled">
                  <div class="ant-select-selection ant-select-selection--single" role="combobox">
                    <div class="ant-select-selection__rendered"></div>
                  </div>
                </div>
              </div>
              <span class="wea-required-icon">*</span>
            </td>
          </tr>
        </tbody>
      </table>
    `

    const browserTrigger = document.querySelector('.wea-browser .ant-select-selection') as HTMLElement
    let browserClicked = 0
    browserTrigger.addEventListener('mousedown', () => browserClicked++)
    browserTrigger.addEventListener('click', () => browserClicked++)

    // Simulate AntD v3 background-tab frozen CSS animation (opacity: 0 while display: block)
    const selectTrigger = document.querySelector('#field16025 .ant-select-selection') as HTMLElement
    let popupEl: HTMLDivElement | null = null
    selectTrigger.addEventListener('click', () => {
      if (!popupEl) {
        popupEl = document.createElement('div')
        popupEl.className = 'ant-select-dropdown slide-up-enter'
        popupEl.style.display = 'block'
        popupEl.style.opacity = '0'
        popupEl.innerHTML = `
          <div id="rc-select-listbox-1">
            <ul role="listbox" class="ant-select-dropdown-menu">
              <li role="option" class="ant-select-dropdown-menu-item">&nbsp;</li>
              <li role="option" class="ant-select-dropdown-menu-item">一级</li>
              <li role="option" class="ant-select-dropdown-menu-item">二级</li>
              <li role="option" class="ant-select-dropdown-menu-item">三级</li>
              <li role="option" class="ant-select-dropdown-menu-item">紧急</li>
            </ul>
          </div>
        `
        document.body.appendChild(popupEl)
        selectTrigger.setAttribute('aria-controls', 'rc-select-listbox-1')
      }
    })
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && popupEl) {
        popupEl.classList.add('ant-select-dropdown-hidden')
      }
    })

    const t0 = Date.now()
    const fields = await discoverInteractiveFormFields(document)
    const elapsed = Date.now() - t0

    expect(browserClicked).toBe(0)
    expect(elapsed).toBeLessThan(150)
    expect(fields).toHaveLength(1)
    expect(fields[0]).toEqual({
      key: '影响范围',
      label: '影响范围',
      kind: 'select',
      selector: '#field16025',
      options: ['一级', '二级', '三级', '紧急'],
      required: true,
    })
    expect(popupEl?.classList.contains('ant-select-dropdown-hidden')).toBe(true)
  })

  it('does not double-toggle AntD v4/v5 dropdowns that open on mousedown', async () => {
    document.body.innerHTML = `
      <div class="ant-form-item">
        <div class="ant-form-item-label"><label>紧急程度</label></div>
        <div class="ant-select" data-fieldmark="urgency">
          <div class="ant-select-selector" role="combobox"></div>
        </div>
      </div>
    `
    const trigger = document.querySelector('.ant-select-selector') as HTMLElement
    let isOpen = false
    let popup: HTMLDivElement | null = null
    const toggle = () => {
      isOpen = !isOpen
      if (isOpen) {
        if (!popup) {
          popup = document.createElement('div')
          popup.className = 'ant-select-dropdown'
          popup.innerHTML = `
            <div role="option" class="ant-select-item-option">普通</div>
            <div role="option" class="ant-select-item-option">加急</div>
          `
          document.body.appendChild(popup)
        }
        popup.classList.remove('ant-select-dropdown-hidden')
      } else if (popup) {
        popup.classList.add('ant-select-dropdown-hidden')
      }
    }
    trigger.addEventListener('mousedown', toggle)
    trigger.addEventListener('click', toggle)

    const fields = await discoverInteractiveFormFields(document)
    expect(fields).toHaveLength(1)
    expect(fields[0].options).toEqual(['普通', '加急'])
  })
})
