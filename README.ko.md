# hwpkit

[English](README.md) | 한국어

HWP 5.0(.hwp)과 HWPX(.hwpx) 문서를 구조를 살려 Markdown, JSON, 평문으로 바꾸는 순수 Go 라이브러리와 CLI입니다. cgo와 외부 의존성이 없습니다 (CFB 리더도 직접 구현).

현재 v0.2: 두 형식을 같은 문서 모델로 읽습니다. HWP 3.x 이하는 `ErrUnsupportedVersion`, 암호·배포용 문서는 `ErrEncrypted`입니다.

## CLI

```console
$ go install github.com/spro1/hwpkit/cmd/hwpkit@latest   # private 저장소: GOPRIVATE=github.com/spro1/* 설정 필요
$ hwpkit md report.hwp -o report.md --assets ./img
$ hwpkit md report.hwpx --tables gfm      # 병합 표도 GFM으로 (값 반복)
$ hwpkit json report.hwpx > report.json
$ hwpkit text report.hwpx
$ hwpkit info report.hwp
format: HWP 5.1.0.1
title: 업무 절차서
sections: 1  paragraphs: 478  tables: 62  images: 53
```

종료 코드: 0 성공, 1 문서를 읽거나 쓰지 못함, 2 사용법 오류.

## 라이브러리

```go
doc, err := hwpkit.OpenFile("report.hwp") // 확장자가 아니라 시그니처로 판별 (.hwp, .hwpx)
if errors.Is(err, hwpkit.ErrEncrypted) { ... }

md.Render(os.Stdout, doc, md.Options{AssetDir: "img"})
json.NewEncoder(os.Stdout).Encode(doc) // 본문 블록마다 "s0/b12" 같은 위치 id
doc.WriteText(os.Stdout)
doc.Meta // Format "HWP"/"HWPX", Version, Title, Author, Created

text, err := hwpkit.Preview(r, size) // 한글이 저장한 미리보기 텍스트. 빠르지만 앞부분만

for _, b := range doc.Blocks() {
    switch v := b.(type) {
    case *hwpkit.Paragraph: // v.Level, v.List, v.Text(), v.Runs (Run.Note = 각주·미주)
    case *hwpkit.Table:     // v.Rows, Cell.RowSpan/ColSpan, Cell.Blocks
    case *hwpkit.Image:     // v.Open()
    case *hwpkit.Equation:  // v.Script (한글 수식 원문)
    case *hwpkit.Unknown:   // 해석하지 않은 개체. 버리지 않고 표시
    }
}
```

일반 진입점은 `hwpkit.Open(r io.ReaderAt, size int64, opts...)`이고, `WithLimits`로 자원 상한을 조일 수 있습니다.

## 출력 규칙

| 요소 | Markdown |
|---|---|
| 개요 수준 1~6 / 7 | `#`~`######` / 굵은 문단 |
| 번호·글머리표 문단 | `1.` / `-`, 깊이만큼 들여쓰기 |
| 병합 없는 표 | GFM 표 |
| 병합 또는 셀 안의 표·그림 | HTML `<table>` (`--tables gfm`이면 값을 반복해 GFM) |
| 그림 | `--assets` 있으면 저장 후 `![](경로)`(경로는 `-o` 파일 기준 상대 경로), 없으면 `[이미지: 이름]` |
| 굵게·기울임·취소선 | `**`·`*`·`~~`. 가장자리 문장부호가 글자와 맞닿으면 `<strong>`·`<em>`·`<del>` (`<strong>「법」</strong>에`) |
| 각주·미주 | `[^n]`과 문서 끝 정의. HTML 표 안에서는 `<sup>[k]</sup>`, 각주는 표 바로 뒤에 나열 |
| 수식 | 코드 스팬에 원문 |
| 머리말·꼬리말 | 기본 생략, `--header-footer`로 포함 |
| 글상자·도형 안의 글자 | 일반 문단으로 출력 (묶음 개체 안까지) |
| 글자 없는 도형, 기타 개체 | `<!-- hwpkit: unsupported control 'rect' -->` |
| 링크 | `http`, `https`, `mailto`, `ftp`, 상대 경로만. `javascript:` 등은 링크를 버리고 글자만 남김 |

## 알려진 한계

- 제목 수준은 추정입니다. 문단 모양이 개요(OUTLINE)이면 그 수준, 아니면 스타일 이름(`개요 N`, `Outline N`, `Heading N`, `제목`)으로 정합니다. 사용자가 개요 스타일을 다른 용도로 바꿔 쓴 문서에서는 틀릴 수 있습니다.
- 자동 번호(개요 번호, 문단 번호)는 파일에 글자로 들어 있지 않아 출력하지 않습니다. 번호 문단은 `1.` 목록으로 나옵니다.
- 본문 줄 앞의 들여쓰기 공백은 Markdown 코드 블록이 되지 않도록 지웁니다 (JSON과 평문에는 그대로 남습니다).
- 하이퍼링크 URL 해석과 표 캡션의 HWP 5.0 레코드 위치는 실물 파일로 확인하지 못했습니다.
- 암호가 걸린 문서와 배포용 문서는 `ErrEncrypted`로 거부합니다 (배포용 복호화는 v0.3 예정).
- 필드(누름틀 등)는 안의 글자만 남깁니다. 변경 추적, 메모, 글맵시는 읽지 않습니다.
- `Image.Name`은 형식마다 다릅니다 (HWPX `image1.png`, HWP `BIN0001.png`).

## 안전성

신뢰할 수 없는 파일을 넣는 용도를 전제로 합니다.

- 압축 해제 총량(`Limits.MaxDecompressed`, 기본 512MB), 파일 크기, 중첩 깊이(기본 32)에 상한이 있고, 넘으면 `ErrLimit`입니다.
- CFB 섹터 체인의 순환, 범위 밖 섹터, 크기 조작은 `ErrMalformed`입니다. 레코드 크기는 남은 스트림 길이와 대조합니다.
- `Open`과 `Preview`에서 패닉은 `ErrMalformed`로 바뀝니다.
- 그림 저장 시 파일 이름을 정규화해 `--assets` 폴더 밖에는 쓰지 않고, 그 안의 기존 파일도 덮어쓰지 않습니다. 한 문서의 그림 읽기는 압축 해제 예산 하나를 함께 씁니다.
- Markdown 출력: 위험한 링크 스킴을 버리고, HTML 주석·표 셀·코드 스팬이 깨지지 않게 이스케이프합니다. 병합 크기를 부풀린 표는 격자를 만들지 않고 HTML로 냅니다.
- `go test -fuzz FuzzOpen`으로 두 형식을 함께 퍼징합니다.

## 문서

- [아키텍처](docs/architecture.ko.md): 패키지 구성, 데이터 흐름, 두 파서의 동작, 안전 설계
- [설계 문서](docs/design.ko.md): 목표, 비목표, 경쟁 확인, 단계
- [구현 기록](docs/implementation.ko.md): 실물 파일로 확인한 규격 값, 결정과 변경 이력

## 개발

```console
$ go test ./...
$ go test -update .                     # 골든 파일 갱신 (testdata/*/want.*)
$ HWPKIT_REAL="$HOME/docs/*.hwp*" go test -run TestReal .   # 실물 문서: 열기 + 미리보기 단어 95% 이상 일치
$ go test -run '^$' -fuzz FuzzOpen -fuzztime 60s .
```

HWP 5.0 테스트 파일은 `hwp5build_test.go`의 테스트용 작성기로 코드에서 만듭니다. `TestHWP5MatchesHWPX`가 같은 내용의 .hwp와 .hwpx가 같은 모델이 되는지 확인합니다.

`testdata/real/`에는 직접 만든 문서만 둡니다. 공공기관 문서는 라이선스가 제각각이라 저장소에 넣지 않습니다 (`.gitignore` 처리).

## 라이선스

[MIT](LICENSE). 한컴 규격 고지는 [NOTICE](NOTICE)에 있으며, 재배포할 때도 유지해야 합니다.

## 고지

본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp) 공개 문서를 참고하여 개발하였습니다.

한컴 공개 규격("한글 문서 파일 구조 5.0", revision 1.3)은 이 문구를 제품의 사용자 인터페이스, 매뉴얼, 도움말, 소스에 모두 기재하도록 요구합니다. hwpkit은 이 README와 README.md, `hwpkit` CLI 도움말, 패키지 문서(`model.go`), [NOTICE](NOTICE)에 기재합니다. 규격 문서 자체는 저장소에 포함하지 않습니다.
