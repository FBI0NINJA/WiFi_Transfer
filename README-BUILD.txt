WiFi-Transfer — source code (native-window version)
إنشاء أحمد سيد

الملفات
-------
main.go            — برنامج Go: سيرفر HTTP محلي، رفع/تنزيل/حذف، QR، اكتشاف عنوان الشبكة،
                     إنهاء البرنامج لما النافذة تقفل (ping من الصفحة + متابعة عملية المتصفح)
launch_windows.go  — فتح النافذة على ويندوز (Edge/Chrome في وضع app)، أيقونة التطبيق،
                     رسائل الخطأ (MessageBox)، منع تشغيل نسختين، حجم النافذة حسب الشاشة
launch_other.go    — بدائل لينكس/ماك للتطوير
page.html          — الواجهة كاملة (HTML+CSS+JS) مدمجة جوه الـ exe بـ //go:embed
icon.ico           — أيقونة البرنامج (بتتحوّل لمصادر ويندوز بـ rsrc)
app.manifest       — مانيفست ويندوز (DPI awareness + asInvoker)
go.mod / go.sum    — الاعتماد الوحيد: github.com/skip2/go-qrcode

طريقة البناء على لينكس (cross-compile)
--------------------------------------
  go mod download
  go install github.com/akavel/rsrc@latest
  $(go env GOPATH)/bin/rsrc -ico icon.ico -manifest app.manifest -arch amd64 -o rsrc_windows_amd64.syso
  $(go env GOPATH)/bin/rsrc -ico icon.ico -manifest app.manifest -arch 386   -o rsrc_windows_386.syso
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -H=windowsgui" -o WiFi-Transfer.exe .
  GOOS=windows GOARCH=386   CGO_ENABLED=0 go build -ldflags "-s -w -H=windowsgui" -o WiFi-Transfer-32bit.exe .

على ويندوز: نفس الخطوات بدون GOOS (بس لازم rsrc للـ syso).

  -H=windowsgui  = من غير نافذة كونسول (برنامج واجهة).
  من غير الـ syso، البرنامج هيشتغل عادي بس بأيقونة الويندوز الافتراضية.

أثناء التطوير (لينكس/ماك)
-------------------------
  go run . -port 8080 -no-window
  ثم افتح http://localhost:8080/

الخيارات
--------
  -port       رقم البورت (افتراضي 8080، ولو مشغول بيجرب اللي بعده)
  -dir        فولدر الملفات المشتركة (افتراضي Shared جنب البرنامج)
  -no-window  سيرفر بس، من غير فتح أي نافذة
  -browser    افتح في المتصفح العادي بدل نافذة التطبيق

كيف النافذة بتشتغل على ويندوز
-----------------------------
- بيدور على msedge.exe أو chrome.exe أو brave.exe في Program Files / LocalAppData.
- بيشغّله بـ --app=URL مع --user-data-dir خاص بالبرنامج في %LOCALAPPDATA%\WiFiTransfer\profile،
  فبيطلع نافذة من غير تابات ولا شريط عناوين، بأيقونة الصفحة (favicon.ico اللي جوه البرنامج)
  وعنوانها من <title> الصفحة.
- لما النافذة تقفل، عملية المتصفح بتخلص، والبرنامج بيقفل بعدها بلحظات. وفي نفس الوقت الصفحة
  بتبعت ping كل 3 ثواني، فلو العملية اتنقلت لعملية تانية البرنامج مش هيقفل بالغلط.
- لو مفيش أي متصفح من دول: بيفتح المتصفح الافتراضي (Fallback) وبيسجّل ده في اللوج.

ملاحظة بصراحة: النافذة هي Chromium في وضع app، مش WebView2 مدمج. السبب إن كود WebView2
بيحتاج تجربة على ويندوز نفسه للتأكد إنه مش هيفتح نافذة فاضية، ومكنش متاح جهاز ويندوز
وقت البناء. الشكل للمستخدم واحد: نافذة برنامج لوحدها بأيقونتها وعنوانها.

ملف اللوج: %LOCALAPPDATA%\WiFiTransfer\log.txt

الترخيص: استخدمه كما تحب.
