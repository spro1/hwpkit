# hwpkit 설계 문서 (가칭)

> 구현 전에 쓴 설계 문서입니다(2026-11-29 초안). v0.1·v0.2는 구현을 마쳤고, 실제 구조는 [architecture.ko.md](architecture.ko.md), 설계에서 바뀐 점과 실물 확인 결과는 [implementation.ko.md](implementation.ko.md)에 있습니다.

- 작성일: 2026-11-29
- 상태: 초안 (코드 작성 전)
- 목표: HWP 5.0과 HWPX 문서를 구조를 보존한 채 읽어 Markdown, JSON, 텍스트로 내보내는 순수 Go 라이브러리와 CLI
- 진행 중인 프로젝트와는 독립된 새 저장소

## 0. 경쟁 확인 결과 (2026-11-29 기준)

1차 확인에서는 Go 구현이 없다고 봤지만, 더 찾으니 있었습니다. 다만 범위가 좁습니다.

| 대상 | 언어 | 하는 일 | 겹치는 정도 |
|---|---|---|---|
| `hanpama/hwp` (v0.1.2, 2025-11) | Go | HWP v5와 HWPX를 **평문으로만** 출력. 표는 ASCII 테두리, 이미지는 `[IMAGE]` 자리표시. 배포용 문서 복호화 지원. 공개 타입 없이 함수 3개 | 중간. 읽기는 되지만 문서 모델과 Markdown이 없음 |
| `sunho/go-hwp` | Go | HWP 파서. 2018년 이후 갱신 없음 | 낮음 |
| `Mineru98/go-hwplib` | Go | 2024-09 이후 갱신 없음. 범위 미확인 | 낮음 |
| `hwpforge`, `hwp2md`, `unhwp`, `openhwp` | Rust | HWP/HWPX ↔ Markdown. 일부는 Python, .NET 바인딩 제공 | 기능은 같지만 Go에서 쓰려면 cgo나 외부 프로세스 필요 |
| `python-hwpx`, `openhanji` | Python | HWPX 파싱과 변환 | 언어가 다름 |
| `@ssabrojs/hwpxjs` | TypeScript | HWP/HWPX 파싱, Markdown·HTML 변환 | 언어가 다름 |

정리하면 Rust, Python, TypeScript는 이미 붐비고, Go에는 평문 추출까지만 있습니다. 남은 자리는 **"cgo 없이 Go에서, 표와 제목 구조를 살린 Markdown/JSON"** 입니다.

확인하지 못한 것:

- Go로 HWP를 다뤄야 하는 사람이 실제로 얼마나 되는지. 이 프로젝트의 가장 큰 불확실성입니다 (11절).
- `hanpama/hwp`의 최신 버전. pkg.go.dev에 "최신 버전이 아님" 표시가 있어 그 뒤로 Markdown이 추가되었을 수 있습니다. 구현 직전에 저장소를 직접 확인해야 합니다.

## 1. 배경과 문제

공공기관과 금융권 문서는 여전히 HWP와 HWPX로 유통됩니다. 이 문서를 LLM이나 검색 색인에 넣으려면 구조가 살아 있는 텍스트가 필요한데, Go 백엔드에서는 선택지가 좁습니다.

- 평문 추출만으로는 표가 무너집니다. 공문서는 핵심 정보가 표에 있는 경우가 많습니다.
- Rust 라이브러리를 쓰려면 cgo 빌드나 별도 프로세스가 필요해 단일 바이너리 배포가 깨집니다.
- 폐쇄망 환경에서는 외부 변환 서비스나 한컴 오피스 자동화를 쓸 수 없습니다.

## 2. 목표와 비목표

### 목표

1. HWP 5.0(.hwp)과 HWPX(.hwpx)를 같은 문서 모델로 읽는다.
2. 문단, 제목 수준, 표(셀 병합 포함), 이미지, 각주와 미주, 머리말과 꼬리말을 구분한다.
3. Markdown, JSON, 평문으로 내보낸다.
4. 순수 Go. cgo 없음. 의존성은 표준 라이브러리 위주.
5. 신뢰할 수 없는 파일을 넣어도 패닉하거나 메모리를 터뜨리지 않는다.

### 비목표

- 쓰기. HWPX 생성과 Markdown → HWPX는 다루지 않습니다. Rust 쪽(`hwpforge`)이 이미 깊게 하고 있고 범위가 몇 배로 커집니다.
- 레이아웃 재현. 쪽 나눔, 글꼴, 정확한 위치는 버립니다.
- HWP 3.x 이하와 HWPML(.hml). 감지해서 지원하지 않는다는 오류만 돌려줍니다.
- 암호가 걸린 문서. 감지해서 오류로 알립니다. 배포용 문서 복호화는 v0.3에서 다룹니다.
- 수식 변환. 한글 수식 스크립트를 원문 그대로 내보냅니다.
- OCR. 이미지 안의 글자는 읽지 않습니다.

## 3. 사용 모습

### 라이브러리

```go
doc, err := hwpkit.OpenFile("report.hwp") // 확장자가 아니라 파일 시그니처로 형식 판별
if err != nil { /* ErrEncrypted, ErrUnsupportedVersion, ... */ }

md.Render(os.Stdout, doc, md.Options{Tables: md.TablesAuto})

for _, b := range doc.Blocks() {
    switch v := b.(type) {
    case *hwpkit.Paragraph: // v.Level, v.Text(), v.Runs
    case *hwpkit.Table:     // v.Rows, 셀의 RowSpan/ColSpan
    case *hwpkit.Image:     // v.Open()으로 원본 바이트
    }
}
```

### CLI

```console
$ hwpkit md report.hwpx -o report.md --assets ./img
$ hwpkit json report.hwp > report.json
$ hwpkit text report.hwp
$ hwpkit info report.hwp
format: HWP 5.1.0.1  compressed: yes  encrypted: no  distribution: no
sections: 3  paragraphs: 412  tables: 9  images: 4
```

## 4. 문서 모델

두 형식을 하나의 중간 표현으로 모읍니다. 출력기는 이 모델만 봅니다.

```go
type Document struct {
    Meta     Meta        // 제목, 작성자, 생성일, 형식과 버전
    Sections []*Section
}
type Section struct {
    Header, Footer []Block
    Body           []Block
}
type Block interface{ isBlock() }

type Paragraph struct {
    Level int        // 0=본문, 1~7=개요 수준
    List  *ListInfo  // 번호·글머리표와 깊이
    Runs  []Run      // Text, Bold, Italic, Underline, Strike, Sup, Sub, Link
    Notes []*Note    // 이 문단에 달린 각주·미주
}
type Table struct {
    Rows    [][]*Cell // Cell: RowSpan, ColSpan, Blocks []Block (셀 안에 표 중첩 가능)
    Caption []Run
}
type Image    struct{ Name, MediaType string; Alt string /* Open() */ }
type Equation struct{ Script string }
type Unknown  struct{ CtrlID string } // 해석하지 않은 컨트롤. 버리지 않고 표시
```

해석하지 못한 컨트롤을 `Unknown`으로 남기는 이유: 조용히 버리면 "문서의 일부가 사라졌다"는 것을 사용자가 알 수 없습니다.

## 5. 형식별 읽기

### 5.1 형식 판별

| 시그니처 | 판정 |
|---|---|
| `D0 CF 11 E0 A1 B1 1A E1` (CFB) + FileHeader 스트림의 "HWP Document File" | HWP 5.0 |
| `PK` (ZIP) + `mimetype`이나 `Contents/content.hpf` | HWPX |
| "HWP Document File V3" 계열 | HWP 3.x → `ErrUnsupportedVersion` |
| 그 외 | `ErrNotHWP` |

`hanpama/hwp`는 확장자로 판별합니다. 업로드된 파일은 확장자가 틀린 경우가 흔해서 시그니처로 봅니다.

### 5.2 HWP 5.0

구조 (세부 값은 구현 전에 한컴 공개 규격 문서와 대조 필요):

| 층 | 내용 |
|---|---|
| 컨테이너 | CFB(OLE2) 복합 파일. 스트림: `FileHeader`, `DocInfo`, `BodyText/Section0…N`, `BinData/*`, `PrvText`, `ViewText/*`(배포용) |
| FileHeader | 256바이트. 버전과 속성 비트(압축, 암호, 배포용 등) |
| 압축 | 속성에 압축 비트가 있으면 DocInfo와 Section 스트림이 raw deflate |
| 레코드 | 32비트 헤더(태그 ID, 레벨, 크기). 크기 필드가 최댓값이면 뒤따르는 4바이트가 실제 크기 |
| DocInfo | 글자 모양, 문단 모양, 스타일, 번호 정의, BinData 목록 |
| 본문 | 문단 헤더 → 문단 텍스트(UTF-16LE, 제어 문자 포함) → 글자 모양 위치 → 컨트롤 헤더(표 `tbl `, 그리기 개체 `gso `, 각주 `fn  `, 미주 `en  `, 수식 `eqed` 등) → 리스트 헤더와 하위 문단 |

구현 순서:

1. CFB 리더. `richardlehane/mscfb`(순수 Go)를 쓰거나, 필요한 부분만 직접 구현합니다. 의존성 0을 지키려면 직접 구현 쪽입니다 (12절).
2. 레코드 스트림을 레벨 기준 트리로 만듭니다.
3. DocInfo에서 스타일과 문단 모양을 읽어 개요 수준 판정에 씁니다.
4. 문단 텍스트의 제어 문자를 해석합니다. 글자 하나짜리 제어(줄 바꿈 등)와 8글자 자리를 차지하는 제어(표, 각주 등 확장 컨트롤)를 구분해야 뒤 글자가 밀리지 않습니다. 가장 버그가 나기 쉬운 부분입니다.
5. 표: 컨트롤 헤더 아래의 표 레코드(행·열 수)와 셀별 리스트 헤더(행·열 주소, 병합 크기)를 읽어 `Table`로 만듭니다.

### 5.3 HWPX

| 경로 | 내용 |
|---|---|
| `mimetype`, `META-INF/container.xml` | 패키지 식별 |
| `Contents/content.hpf` | 매니페스트와 읽는 순서 |
| `Contents/header.xml` | 글자 모양, 문단 모양, 스타일, 번호 정의 |
| `Contents/section0.xml …` | 본문. 문단(`hp:p`) → 런(`hp:run`) → 텍스트(`hp:t`), 표(`hp:tbl` → `hp:tr` → `hp:tc`, 셀 주소와 병합 크기) |
| `BinData/*` | 이미지 등 |

`encoding/xml`의 토큰 스트림으로 읽습니다. 전체를 구조체로 언마샬하지 않는 이유는 큰 문서의 메모리와, 규격에 없는 요소를 만나도 건너뛸 수 있게 하기 위해서입니다.

### 5.4 제목 수준 판정

HWP에는 Markdown 같은 명시적 제목이 없어서 추정합니다. 순서대로 적용합니다.

1. 문단 모양의 개요 수준 → `Level`
2. 스타일 이름이 "개요 N", "제목", "Heading N" 계열 → `Level`
3. 둘 다 아니면 본문

### 5.5 공문서 글머리표 (선택 기능)

정부 보고서는 스타일 대신 문자로 위계를 표현합니다 (□ → ○ → - → ㆍ, 그리고 ※). `md.Options.GovBullets`를 켜면 문단 첫 글자를 보고 목록 깊이로 바꿉니다.

```
□ 추진 배경                  →  - 추진 배경
  ○ 현황                     →    - 현황
    - 세부 내용              →      - 세부 내용
```

기본은 끕니다. 추정이라 틀릴 수 있기 때문입니다. 다른 언어의 라이브러리들과 구분되는 한국 문서 특화 기능이고, RAG에서 청크 경계를 잡는 데 직접 쓸모가 있습니다.

## 6. 출력

### 6.1 Markdown

| 요소 | 출력 |
|---|---|
| 제목 | `#` ~ `######`. 7수준은 굵은 문단 |
| 표, 병합 없음 | GFM 표 |
| 표, 병합 있음 또는 셀 안에 블록 | `TablesAuto`면 HTML `<table>`로 내보냄. `TablesGFM`이면 병합을 풀어 값을 반복 |
| 이미지 | `--assets`가 있으면 파일로 저장하고 `![alt](path)`, 없으면 `[이미지: 이름]` |
| 각주·미주 | `[^n]`과 문서 끝 정의 |
| 수식 | 코드 스팬에 원문 스크립트 |
| 머리말·꼬리말 | 기본 생략. 옵션으로 포함 |
| Unknown | HTML 주석 `<!-- hwpkit: unsupported control 'xxxx' -->` |

### 6.2 JSON

4절의 모델을 그대로 직렬화합니다. 각 블록에 섹션 번호와 순번을 넣어 RAG에서 출처 위치로 쓸 수 있게 합니다.

### 6.3 평문

표는 탭 구분. `PrvText` 스트림만 읽는 빠른 경로(`hwpkit.Preview`)도 제공합니다. 미리보기 텍스트는 문서 앞부분만 담고 있어 전체 추출을 대신하지는 못합니다.

## 7. 안전성

파서는 외부에서 받은 파일을 여는 용도라 여기를 설계에 포함합니다.

| 위협 | 대응 |
|---|---|
| 압축 폭탄 (deflate, ZIP) | 스트림별·전체 해제 크기 상한 (`Limits` 옵션, 기본 512MB) |
| 레코드 크기 조작 | 남은 스트림 길이와 대조. 넘으면 오류 |
| CFB 섹터 체인 순환 | 방문 표시로 끊음 |
| 깊은 중첩 (표 안의 표) | 깊이 상한 |
| ZIP 경로 탈출 | 이미지 저장 시 파일 이름을 정규화하고 대상 폴더 밖이면 거부 |
| 패닉 | 공개 API 경계에서 오류로 변환. `go test -fuzz`를 CI에 상시 포함 |

## 8. 패키지 구조

```
hwpkit/            Document 모델, Open, OpenFile, 오류 타입, Limits
internal/cfb/      CFB 리더 (직접 구현하는 경우)
internal/hwp5/     FileHeader, 레코드, DocInfo, 본문, 컨트롤
internal/hwpx/     패키지, header.xml, section XML
md/                Markdown 출력
jsonout/           JSON 출력
text/              평문 출력
cmd/hwpkit/        CLI
testdata/          직접 만든 픽스처와 골든 파일
```

`io.ReaderAt`과 크기를 받는 `Open`을 기본으로 둡니다. 두 형식 모두 임의 접근이 필요하기 때문입니다.

## 9. 테스트

| 층 | 방법 |
|---|---|
| 레코드·제어 문자 | 바이트 픽스처 단위 테스트 |
| 문서 | 직접 작성한 문서(표 병합, 중첩 표, 각주, 이미지, 개요 수준, 다단)를 .hwp와 .hwpx 양쪽으로 저장해 **같은 모델이 나오는지** 비교 |
| 출력 | 골든 파일 |
| 교차 검증 | 같은 파일을 Rust 구현(`unhwp` 등)으로 변환한 결과와 텍스트 일치율 비교. 개발용 스크립트로만 두고 CI 의존성에는 넣지 않음 |
| 퍼징 | 레코드 파서, CFB, XML 진입점 |

픽스처는 직접 만든 문서만 저장소에 넣습니다. 공공기관 문서는 공개되어 있어도 라이선스(공공누리 유형)가 제각각이라 저장소에 포함하지 않습니다.

## 10. 단계

| 단계 | 범위 | 완료 기준 |
|---|---|---|
| v0.1 | HWPX 읽기 전체, 문서 모델, Markdown·JSON·평문, CLI | 픽스처 전부 골든 일치 |
| v0.2 | HWP 5.0 읽기 (문단, 표, 이미지, 각주), 두 형식 모델 일치 테스트, 퍼징 | 같은 문서의 .hwp와 .hwpx 결과가 일치 |
| v0.3 | 배포용 문서 복호화, 공문서 글머리표, 머리말·꼬리말, 성능 손질 | 100쪽 문서 1초 이내 |
| 이후 | 글상자·도형 안 텍스트, 필드와 누름틀, 변경 추적, 청크 분할 도우미 | - |

HWPX를 먼저 하는 이유: XML이라 구현이 빠르고, 문서 모델을 먼저 굳힐 수 있으며, 공공기관이 HWPX로 옮겨 가는 중이기 때문입니다. HWP 5.0은 작업량의 절반 이상을 차지합니다.

## 11. 위험

| 위험 | 대응 |
|---|---|
| **Go 쪽 수요가 작을 수 있음** | 가장 큰 위험. 구현 전에 확인: `hanpama/hwp`의 스타와 이슈, GitHub에서 Go 프로젝트가 HWP를 외부 프로세스로 처리하는 사례 검색, 국내 Go 커뮤니티에 물어보기. 근거가 약하면 v0.1(HWPX만)에서 멈출 수 있게 단계를 나눔 |
| `hanpama/hwp`가 Markdown을 추가함 | 구현 직전 재확인. 추가되었다면 새로 만들지 않고 기여하는 쪽이 맞음 |
| HWP 5.0 규격의 빈틈과 버전 차이 | 한컴 공개 규격과 Rust 구현(MIT)의 동작을 참고. 모르는 레코드는 건너뛰고 `Unknown`으로 표시 |
| 한컴 규격 사용 조건 | 한컴 공개 규격은 참고해 개발했다는 고지 문구를 요구하는 것으로 알고 있음. 정확한 문구와 조건을 규격 문서에서 확인해 README와 LICENSE 고지에 반영 |
| 범위가 큼. 세 프로젝트 중 가장 오래 걸림 | 읽기 전용으로 고정. 쓰기 요청은 비목표로 안내 |

## 12. 결정이 필요한 것

1. 수요 확인을 먼저 할지. 권장: v0.1 착수 전에 11절 첫 항목의 확인을 하루 정도 들여서 합니다.
2. CFB 리더를 직접 구현할지 `mscfb`를 쓸지. 직접 구현하면 의존성 0이지만 며칠이 더 듭니다.
3. 이름. `hwpkit`(기본안), `gohwp`, `hwpread`. CLI 이름 `hwp2md`는 Rust 프로젝트가 쓰고 있어 피합니다.
4. 병합 표의 기본 출력을 HTML로 할지 GFM으로 풀지. 이 문서는 HTML을 기본으로 두었습니다.

## 참고

- hanpama/hwp — https://pkg.go.dev/github.com/hanpama/hwp
- sunho/go-hwp — https://pkg.go.dev/github.com/sunho/go-hwp/hwp
- HwpForge (Rust) — https://ai-screams.github.io/HwpForge/print.html
- hwp2md (Rust) — https://github.com/hephaex/hwp2md
- unhwp (Rust) — https://docs.rs/crate/unhwp/0.5.3
- openhwp (Rust) — https://github.com/openhwp/openhwp
- python-hwpx — https://github.com/airmang/python-hwpx
