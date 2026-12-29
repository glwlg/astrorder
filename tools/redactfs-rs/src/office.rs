use crate::redactor::{HitRecord, RedactionEngine};
use quick_xml::events::{BytesText, Event};
use quick_xml::{Reader, Writer};
use std::collections::HashMap;
use std::io::{Cursor, Read, Write};
use zip::write::SimpleFileOptions;
use zip::{ZipArchive, ZipWriter};

/// Losslessly redacts OpenXML Office archives (`.docx`, `.xlsx`, `.pptx`) in pure Rust.
/// Returns `(redacted_bytes, aggregated_hits)`.
/// If zero sensitive matches are found across all XML entries, returns the original bytes unchanged.
pub fn redact_office_bytes(
    ext: &str,
    raw: &[u8],
    engine: &RedactionEngine,
) -> Result<(Vec<u8>, Vec<HitRecord>), String> {
    let reader = Cursor::new(raw);
    let mut archive = ZipArchive::new(reader).map_err(|e| format!("invalid zip/office file: {}", e))?;

    let mut hits_map: HashMap<String, HitRecord> = HashMap::new();
    let mut modified_entries: HashMap<usize, Vec<u8>> = HashMap::new();

    for i in 0..archive.len() {
        let mut entry = archive
            .by_index(i)
            .map_err(|e| format!("zip entry {} read error: {}", i, e))?;
        let name = entry.name().to_string();
        if entry.is_dir() {
            continue;
        }
        let target_kind = classify_office_xml_entry(ext, &name);
        if target_kind == EntryKind::Skip {
            continue;
        }
        let mut xml_bytes = Vec::with_capacity(entry.size() as usize);
        entry
            .read_to_end(&mut xml_bytes)
            .map_err(|e| format!("read {}: {}", name, e))?;

        let (out_xml, hits) = match target_kind {
            EntryKind::WordParagraph => redact_xml_grouped(&xml_bytes, b"p", b"t", engine)?,
            EntryKind::PowerPointParagraph => redact_xml_grouped(&xml_bytes, b"p", b"t", engine)?,
            EntryKind::ExcelSharedStrings => redact_xml_grouped(&xml_bytes, b"si", b"t", engine)?,
            EntryKind::ExcelComments => redact_xml_grouped(&xml_bytes, b"text", b"t", engine)?,
            EntryKind::ExcelWorksheet => redact_excel_worksheet(&xml_bytes, engine)?,
            EntryKind::DocProps => redact_doc_props(&xml_bytes, engine)?,
            EntryKind::Skip => continue,
        };

        if !hits.is_empty() {
            for h in hits {
                let key = format!("{}|{}", h.placeholder, h.value_hash);
                hits_map
                    .entry(key)
                    .and_modify(|e| e.count += h.count)
                    .or_insert(h);
            }
            modified_entries.insert(i, out_xml);
        }
    }

    if modified_entries.is_empty() {
        return Ok((raw.to_vec(), Vec::new()));
    }

    // Re-pack ZIP preserving every untouched entry verbatim and recompressing only modified XMLs.
    let mut out_buf = Cursor::new(Vec::with_capacity(raw.len() + 1024));
    {
        let mut writer = ZipWriter::new(&mut out_buf);
        for i in 0..archive.len() {
            let entry = archive
                .by_index(i)
                .map_err(|e| format!("zip re-read entry {}: {}", i, e))?;
            if let Some(new_bytes) = modified_entries.get(&i) {
                let opts = SimpleFileOptions::default()
                    .compression_method(entry.compression())
                    .unix_permissions(entry.unix_mode().unwrap_or(0o644));
                writer
                    .start_file(entry.name(), opts)
                    .map_err(|e| format!("zip start_file {}: {}", entry.name(), e))?;
                writer
                    .write_all(new_bytes)
                    .map_err(|e| format!("zip write {}: {}", entry.name(), e))?;
            } else {
                writer
                    .raw_copy_file(entry)
                    .map_err(|e| format!("zip raw_copy_file: {}", e))?;
            }
        }
        writer
            .finish()
            .map_err(|e| format!("zip finish error: {}", e))?;
    }

    let mut hits: Vec<HitRecord> = hits_map.into_values().collect();
    hits.sort_by(|a, b| b.count.cmp(&a.count).then_with(|| a.placeholder.cmp(&b.placeholder)));
    Ok((out_buf.into_inner(), hits))
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum EntryKind {
    Skip,
    WordParagraph,
    PowerPointParagraph,
    ExcelSharedStrings,
    ExcelWorksheet,
    ExcelComments,
    DocProps,
}

fn classify_office_xml_entry(ext: &str, name: &str) -> EntryKind {
    let low = name.to_ascii_lowercase();
    if low == "docprops/core.xml" || low == "docprops/app.xml" {
        return EntryKind::DocProps;
    }
    match ext {
        "docx" => {
            if low == "word/document.xml"
                || low == "word/comments.xml"
                || low == "word/footnotes.xml"
                || low == "word/endnotes.xml"
                || (low.starts_with("word/header") && low.ends_with(".xml"))
                || (low.starts_with("word/footer") && low.ends_with(".xml"))
            {
                EntryKind::WordParagraph
            } else {
                EntryKind::Skip
            }
        }
        "xlsx" => {
            if low == "xl/sharedstrings.xml" {
                EntryKind::ExcelSharedStrings
            } else if low.starts_with("xl/worksheets/sheet") && low.ends_with(".xml") {
                EntryKind::ExcelWorksheet
            } else if low.starts_with("xl/comments") && low.ends_with(".xml") {
                EntryKind::ExcelComments
            } else {
                EntryKind::Skip
            }
        }
        "pptx" => {
            if (low.starts_with("ppt/slides/slide") && low.ends_with(".xml"))
                || (low.starts_with("ppt/notesslides/notesslide") && low.ends_with(".xml"))
                || (low.starts_with("ppt/comments/") && low.ends_with(".xml"))
            {
                EntryKind::PowerPointParagraph
            } else {
                EntryKind::Skip
            }
        }
        _ => EntryKind::Skip,
    }
}

fn local_name(full: &[u8]) -> &[u8] {
    match full.iter().rposition(|&b| b == b':') {
        Some(idx) => &full[idx + 1..],
        None => full,
    }
}

/// Paragraph/group-aware XML text redactor:
/// Buffers events inside each `<*:group_tag>` (e.g. `<w:p>`, `<a:p>`, `<si>`),
/// concatenates all `<*:text_tag>` runs (catching Word/PPT split runs like `<w:t>郭</w:t><w:t>路伟</w:t>`),
/// runs the redaction engine once on the joined string, and maps exact-char slices back into each run.
fn redact_xml_grouped(
    xml: &[u8],
    group_tag: &[u8],
    text_tag: &[u8],
    engine: &RedactionEngine,
) -> Result<(Vec<u8>, Vec<HitRecord>), String> {
    let mut reader = Reader::from_reader(xml);
    reader.config_mut().trim_text(false);
    let mut writer = Writer::new(Vec::with_capacity(xml.len() + 64));

    let mut buf = Vec::new();
    let mut all_hits: Vec<HitRecord> = Vec::new();
    let mut group_depth = 0usize;
    let mut text_depth = 0usize;
    let mut group_events: Vec<Event<'static>> = Vec::new();
    // (event_index_in_group_events, decoded_utf8_text)
    let mut text_slots: Vec<(usize, String)> = Vec::new();

    loop {
        buf.clear();
        let ev = reader
            .read_event_into(&mut buf)
            .map_err(|e| format!("xml parse error: {}", e))?;
        match ev {
            Event::Eof => break,
            Event::Start(ref e) => {
                let is_group = local_name(e.name().as_ref()) == group_tag;
                let is_text = local_name(e.name().as_ref()) == text_tag;
                if is_group {
                    if group_depth == 0 {
                        group_events.clear();
                        text_slots.clear();
                    }
                    group_depth += 1;
                }
                if group_depth > 0 {
                    if is_text {
                        text_depth += 1;
                    }
                    group_events.push(ev.into_owned());
                } else {
                    writer
                        .write_event(ev)
                        .map_err(|e| format!("xml write error: {}", e))?;
                }
            }
            Event::End(ref e) => {
                let is_group = local_name(e.name().as_ref()) == group_tag;
                let is_text = local_name(e.name().as_ref()) == text_tag;
                if group_depth > 0 {
                    if is_text && text_depth > 0 {
                        text_depth -= 1;
                    }
                    group_events.push(ev.into_owned());
                    if is_group {
                        group_depth -= 1;
                        if group_depth == 0 {
                            flush_group(
                                &mut writer,
                                &mut group_events,
                                &text_slots,
                                engine,
                                &mut all_hits,
                            )?;
                            group_events.clear();
                            text_slots.clear();
                        }
                    }
                } else {
                    writer
                        .write_event(ev)
                        .map_err(|e| format!("xml write error: {}", e))?;
                }
            }
            Event::Text(ref e) => {
                if group_depth > 0 {
                    let idx = group_events.len();
                    if text_depth > 0 {
                        let decoded = e
                            .unescape()
                            .map_err(|err| format!("xml unescape error: {}", err))?
                            .into_owned();
                        text_slots.push((idx, decoded));
                    }
                    group_events.push(ev.into_owned());
                } else {
                    writer
                        .write_event(ev)
                        .map_err(|e| format!("xml write error: {}", e))?;
                }
            }
            other => {
                if group_depth > 0 {
                    group_events.push(other.into_owned());
                } else {
                    writer
                        .write_event(other)
                        .map_err(|e| format!("xml write error: {}", e))?;
                }
            }
        }
    }

    // Flush any unclosed trailing buffer defensively
    if !group_events.is_empty() {
        flush_group(
            &mut writer,
            &mut group_events,
            &text_slots,
            engine,
            &mut all_hits,
        )?;
    }

    Ok((writer.into_inner(), all_hits))
}

fn flush_group(
    writer: &mut Writer<Vec<u8>>,
    events: &mut [Event<'static>],
    text_slots: &[(usize, String)],
    engine: &RedactionEngine,
    all_hits: &mut Vec<HitRecord>,
) -> Result<(), String> {
    if !text_slots.is_empty() {
        let mut combined = String::new();
        for (_, s) in text_slots {
            combined.push_str(s);
        }
        let (redacted, hits) = engine.redact_text(&combined);
        if !hits.is_empty() {
            all_hits.extend(hits);
            let orig_chars = combined.chars().count();
            let red_chars: Vec<char> = redacted.chars().collect();
            if red_chars.len() == orig_chars {
                // Exact equal-length mapping: preserve every single formatting run boundary!
                let mut offset = 0usize;
                for (ev_idx, orig_slice) in text_slots {
                    let len = orig_slice.chars().count();
                    let next_text: String = red_chars[offset..offset + len].iter().collect();
                    offset += len;
                    events[*ev_idx] = Event::Text(BytesText::new(&next_text).into_owned());
                }
            } else {
                // Non-equal-length fallback (e.g. "label" mode): put whole redacted string in first slot
                for (i, (ev_idx, _)) in text_slots.iter().enumerate() {
                    let next_text = if i == 0 { redacted.as_str() } else { "" };
                    events[*ev_idx] = Event::Text(BytesText::new(next_text).into_owned());
                }
            }
        }
    }
    for ev in events.iter() {
        writer
            .write_event(ev.borrow())
            .map_err(|e| format!("xml flush error: {}", e))?;
    }
    Ok(())
}

/// Redacts inline strings (`<is><t>`) and raw numeric sensitive cells (`<c><v>13812345678</v></c>`)
/// in Excel worksheet XMLs without touching shared-string table indices (`t="s"`).
fn redact_excel_worksheet(
    xml: &[u8],
    engine: &RedactionEngine,
) -> Result<(Vec<u8>, Vec<HitRecord>), String> {
    let mut reader = Reader::from_reader(xml);
    reader.config_mut().trim_text(false);
    let mut writer = Writer::new(Vec::with_capacity(xml.len() + 64));

    let mut buf = Vec::new();
    let mut all_hits: Vec<HitRecord> = Vec::new();
    let mut in_shared_string_cell = false;
    let mut in_cell_value = false;
    let mut in_inline_text = false;

    loop {
        buf.clear();
        let ev = reader
            .read_event_into(&mut buf)
            .map_err(|e| format!("xlsx sheet parse error: {}", e))?;
        match ev {
            Event::Eof => break,
            Event::Start(ref e) => {
                let qname = e.name();
                let lname = local_name(qname.as_ref());
                if lname == b"c" {
                    in_shared_string_cell = false;
                    for attr in e.attributes().flatten() {
                        if attr.key.as_ref() == b"t" && attr.value.as_ref() == b"s" {
                            in_shared_string_cell = true;
                        }
                    }
                } else if lname == b"v" && !in_shared_string_cell {
                    in_cell_value = true;
                } else if lname == b"t" {
                    in_inline_text = true;
                }
                writer
                    .write_event(ev)
                    .map_err(|e| format!("xlsx write error: {}", e))?;
            }
            Event::End(ref e) => {
                let qname = e.name();
                let lname = local_name(qname.as_ref());
                if lname == b"c" {
                    in_shared_string_cell = false;
                    in_cell_value = false;
                } else if lname == b"v" {
                    in_cell_value = false;
                } else if lname == b"t" {
                    in_inline_text = false;
                }
                writer
                    .write_event(ev)
                    .map_err(|e| format!("xlsx write error: {}", e))?;
            }
            Event::Text(ref e) if in_cell_value || in_inline_text => {
                let decoded = e
                    .unescape()
                    .map_err(|err| format!("xlsx unescape error: {}", err))?
                    .into_owned();
                let (redacted, hits) = engine.redact_text(&decoded);
                if !hits.is_empty() {
                    all_hits.extend(hits);
                    writer
                        .write_event(Event::Text(BytesText::new(&redacted)))
                        .map_err(|e| format!("xlsx write text error: {}", e))?;
                } else {
                    writer
                        .write_event(ev)
                        .map_err(|e| format!("xlsx write error: {}", e))?;
                }
            }
            other => {
                writer
                    .write_event(other)
                    .map_err(|e| format!("xlsx write error: {}", e))?;
            }
        }
    }

    Ok((writer.into_inner(), all_hits))
}

/// Redacts sensitive metadata properties in `docProps/core.xml` and `docProps/app.xml`
/// (e.g. author name, company name, lastModifiedBy, document title).
fn redact_doc_props(
    xml: &[u8],
    engine: &RedactionEngine,
) -> Result<(Vec<u8>, Vec<HitRecord>), String> {
    let mut reader = Reader::from_reader(xml);
    reader.config_mut().trim_text(false);
    let mut writer = Writer::new(Vec::with_capacity(xml.len() + 32));

    let mut buf = Vec::new();
    let mut all_hits: Vec<HitRecord> = Vec::new();
    let mut in_prop = false;

    loop {
        buf.clear();
        let ev = reader
            .read_event_into(&mut buf)
            .map_err(|e| format!("docProps parse error: {}", e))?;
        match ev {
            Event::Eof => break,
            Event::Start(ref e) => {
                let qname = e.name();
                let lname = local_name(qname.as_ref());
                in_prop = matches!(
                    lname,
                    b"creator"
                        | b"lastModifiedBy"
                        | b"title"
                        | b"subject"
                        | b"description"
                        | b"keywords"
                        | b"Company"
                        | b"Manager"
                );
                writer
                    .write_event(ev)
                    .map_err(|e| format!("docProps write error: {}", e))?;
            }
            Event::End(_) => {
                in_prop = false;
                writer
                    .write_event(ev)
                    .map_err(|e| format!("docProps write error: {}", e))?;
            }
            Event::Text(ref e) if in_prop => {
                let decoded = e
                    .unescape()
                    .map_err(|err| format!("docProps unescape error: {}", err))?
                    .into_owned();
                let (redacted, hits) = engine.redact_text(&decoded);
                if !hits.is_empty() {
                    all_hits.extend(hits);
                    writer
                        .write_event(Event::Text(BytesText::new(&redacted)))
                        .map_err(|e| format!("docProps write text error: {}", e))?;
                } else {
                    writer
                        .write_event(ev)
                        .map_err(|e| format!("docProps write error: {}", e))?;
                }
            }
            other => {
                writer
                    .write_event(other)
                    .map_err(|e| format!("docProps write error: {}", e))?;
            }
        }
    }

    Ok((writer.into_inner(), all_hits))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::SandboxConfig;
    use crate::redactor::term;

    fn build_zip(entries: &[(&str, &str)]) -> Vec<u8> {
        let mut cursor = Cursor::new(Vec::new());
        {
            let mut zw = ZipWriter::new(&mut cursor);
            let opts = SimpleFileOptions::default();
            for (name, content) in entries {
                zw.start_file(*name, opts).unwrap();
                zw.write_all(content.as_bytes()).unwrap();
            }
            zw.finish().unwrap();
        }
        cursor.into_inner()
    }

    fn read_zip_entry(zip_bytes: &[u8], name: &str) -> String {
        let mut ar = ZipArchive::new(Cursor::new(zip_bytes)).unwrap();
        let mut f = ar.by_name(name).unwrap();
        let mut s = String::new();
        f.read_to_string(&mut s).unwrap();
        s
    }

    #[test]
    fn docx_handles_split_runs_and_metadata() {
        let mut cfg = SandboxConfig::default();
        cfg.custom_terms = vec![
            term("郭路伟", "person"),
            term("星辰科技", "company"),
            term("Project-Apollo", "project"),
        ];
        let eng = RedactionEngine::new(cfg);

        // Simulate Word splitting "郭路伟" across two <w:r><w:t> runs!
        let doc_xml = r#"<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p>
      <w:r><w:t>负责人：</w:t></w:r>
      <w:r><w:rPr><w:b/></w:rPr><w:t>郭</w:t></w:r>
      <w:r><w:t>路伟（星辰科技 / Project-Apollo），电话 13812345678</w:t></w:r>
    </w:p>
  </w:body>
</w:document>"#;
        let core_xml = r#"<?xml version="1.0" encoding="UTF-8"?>
<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <dc:creator>郭路伟</dc:creator>
</cp:coreProperties>"#;

        let raw = build_zip(&[
            ("word/document.xml", doc_xml),
            ("docProps/core.xml", core_xml),
        ]);
        let (out, hits) = redact_office_bytes("docx", &raw, &eng).unwrap();
        assert!(!hits.is_empty());

        let out_doc = read_zip_entry(&out, "word/document.xml");
        let out_core = read_zip_entry(&out, "docProps/core.xml");
        assert!(!out_doc.contains("郭"));
        assert!(!out_doc.contains("路伟"));
        assert!(!out_doc.contains("星辰科技"));
        assert!(!out_doc.contains("Project-Apollo"));
        assert!(!out_doc.contains("13812345678"));
        // Verify formatting run <w:b/> preserved & split runes cleanly mapped: "郭"->"脱", "路伟"->"敏词"
        assert!(out_doc.contains("<w:b/>"));
        assert!(out_doc.contains("<w:t>脱</w:t>"));
        assert!(out_doc.contains("<w:t>敏词（脱敏脱敏 / Masking-Masked），电话 13000001111</w:t>"));
        assert!(out_core.contains("<dc:creator>脱敏词</dc:creator>"));
    }

    #[test]
    fn xlsx_redacts_shared_strings_and_numeric_phone_cells() {
        let mut cfg = SandboxConfig::default();
        cfg.custom_terms = vec![term("星辰科技", "company")];
        let eng = RedactionEngine::new(cfg);

        let ss_xml = r#"<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>客户：星辰科技</t></si>
</sst>"#;
        let sheet_xml = r#"<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="s"><v>0</v></c>
      <c r="B1"><v>13812345678</v></c>
    </row>
  </sheetData>
</worksheet>"#;

        let raw = build_zip(&[
            ("xl/sharedStrings.xml", ss_xml),
            ("xl/worksheets/sheet1.xml", sheet_xml),
        ]);
        let (out, hits) = redact_office_bytes("xlsx", &raw, &eng).unwrap();
        assert_eq!(hits.len(), 2);
        let out_ss = read_zip_entry(&out, "xl/sharedStrings.xml");
        let out_sheet = read_zip_entry(&out, "xl/worksheets/sheet1.xml");
        assert!(out_ss.contains("<t>客户：脱敏脱敏</t>"));
        assert!(out_sheet.contains("<v>13000001111</v>"));
        // Shared string index 0 untouched!
        assert!(out_sheet.contains(r#"<c r="A1" t="s"><v>0</v></c>"#));
    }

    #[test]
    fn pptx_redacts_slide_paragraphs() {
        let mut cfg = SandboxConfig::default();
        cfg.custom_terms = vec![term("郭路伟", "person")];
        let eng = RedactionEngine::new(cfg);

        let slide_xml = r#"<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody>
    <a:p><a:r><a:t>汇报人：郭路伟</a:t></a:r></a:p>
  </p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>"#;

        let raw = build_zip(&[("ppt/slides/slide1.xml", slide_xml)]);
        let (out, hits) = redact_office_bytes("pptx", &raw, &eng).unwrap();
        assert_eq!(hits.len(), 1);
        let out_slide = read_zip_entry(&out, "ppt/slides/slide1.xml");
        assert!(out_slide.contains("<a:t>汇报人：脱敏词</a:t>"));
    }
}
