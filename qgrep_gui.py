"""
qgrep_gui.py — qgrep aracı için PyQt5 masaüstü arayüzü (Görsel Programlama ödevi)

Mantık:
  - Kullanıcı bir "desen" (aranacak kelime) ve bir "klasör" seçer.
  - "Ara" butonuna basınca, ARKA PLANDA komut satırı aracımız qgrep çalışır:
        qgrep -json <desen> <klasör>
    Yani arayüz hiçbir arama yapmaz; sistem programlama dersinde yazdığımız
    tool'u çağırır ve onun JSON çıktısını ekranda tabloya döker.
  - "Önizle / Değiştir" ile bulunan kelimeyi topluca değiştirebilir.

Çalıştırmak için (Windows):
    pip install PyQt5
    python qgrep_gui.py
  Not: qgrep.exe bu dosyayla AYNI klasörde olmalı.
"""

import os
import sys
import json
import subprocess

from PyQt5.QtWidgets import (
    QApplication, QWidget, QLabel, QLineEdit, QPushButton, QCheckBox,
    QTableWidget, QTableWidgetItem, QFileDialog, QVBoxLayout, QHBoxLayout,
    QMessageBox, QHeaderView, QPlainTextEdit
)
from PyQt5.QtCore import Qt, QThread, pyqtSignal


# ---------------------------------------------------------------------------
# Yardımcı: qgrep çalıştırılabilir dosyasının yolunu bul
# ---------------------------------------------------------------------------

def qgrep_path():
    """qgrep.exe (Windows) / qgrep (Linux) dosyasını bu script'in yanında arar.
    Bulamazsa sadece adını döner (PATH'te aranır)."""
    base = os.path.dirname(os.path.abspath(__file__))
    name = "qgrep.exe" if os.name == "nt" else "qgrep"
    local = os.path.join(base, name)
    return local if os.path.exists(local) else name


def run_qgrep(args):
    """qgrep'i verilen argümanlarla çalıştırır, (stdout, returncode) döner.
    Windows'ta arka planda siyah konsol penceresi açılmasını engeller."""
    cmd = [qgrep_path()] + args
    kwargs = dict(capture_output=True, text=True, encoding="utf-8")
    if os.name == "nt":
        # CREATE_NO_WINDOW: konsol penceresi flash etmesin
        kwargs["creationflags"] = 0x08000000
    result = subprocess.run(cmd, **kwargs)
    return result.stdout, result.returncode


# ---------------------------------------------------------------------------
# Arama işçisi (ayrı iş parçacığı) — arayüz donmasın diye
# ---------------------------------------------------------------------------

class SearchWorker(QThread):
    # Sinyal: (sonuç_listesi, hata_mesajı)
    done = pyqtSignal(list, str)

    def __init__(self, pattern, folder, ignore_case, ext, word, fixed):
        super().__init__()
        self.pattern = pattern
        self.folder = folder
        self.ignore_case = ignore_case
        self.ext = ext
        self.word = word
        self.fixed = fixed

    def run(self):
        args = ["-json"]
        if self.ignore_case:
            args.append("-i")
        if self.word:
            args.append("-word")
        if self.fixed:
            args.append("-F")
        if self.ext.strip():
            args += ["-ext", self.ext.strip()]
        args += [self.pattern, self.folder]
        try:
            out, _ = run_qgrep(args)
            rows = []
            if out.strip():
                data = json.loads(out)
                for fileres in data.get("results", []):
                    path = fileres["path"]
                    for m in fileres.get("matches", []):
                        rows.append((path, m["line"], m["text"].strip()))
            self.done.emit(rows, "")
        except FileNotFoundError:
            self.done.emit([], "qgrep bulunamadı. qgrep.exe bu klasörde mi?")
        except Exception as e:
            self.done.emit([], f"Hata: {e}")


# ---------------------------------------------------------------------------
# Ana pencere
# ---------------------------------------------------------------------------

class MainWindow(QWidget):
    def __init__(self):
        super().__init__()
        self.setWindowTitle("qgrep — Kod Arama ve Değiştirme")
        self.resize(820, 560)
        self.worker = None
        self._build_ui()

    def _build_ui(self):
        root = QVBoxLayout(self)

        # --- Satır 1: Desen ve klasör seçimi ---
        row1 = QHBoxLayout()
        row1.addWidget(QLabel("Aranan:"))
        self.pattern_edit = QLineEdit()
        self.pattern_edit.setPlaceholderText("örn. TODO  veya  func main")
        self.pattern_edit.returnPressed.connect(self.on_search)
        row1.addWidget(self.pattern_edit, 3)

        row1.addWidget(QLabel("Klasör:"))
        self.folder_edit = QLineEdit(os.getcwd())
        row1.addWidget(self.folder_edit, 3)
        browse = QPushButton("Gözat")
        browse.clicked.connect(self.on_browse)
        row1.addWidget(browse)
        root.addLayout(row1)

        # --- Satır 2: Seçenekler ---
        row2 = QHBoxLayout()
        self.case_box = QCheckBox("Harf duyarsız (-i)")
        row2.addWidget(self.case_box)
        self.word_box = QCheckBox("Tam kelime (-word)")
        row2.addWidget(self.word_box)
        self.fixed_box = QCheckBox("Düz metin (-F)")
        row2.addWidget(self.fixed_box)
        row2.addWidget(QLabel("Uzantılar:"))
        self.ext_edit = QLineEdit()
        self.ext_edit.setPlaceholderText("go,py,js  (boş = hepsi)")
        self.ext_edit.setMaximumWidth(200)
        row2.addWidget(self.ext_edit)
        self.search_btn = QPushButton("🔍  Ara")
        self.search_btn.clicked.connect(self.on_search)
        row2.addWidget(self.search_btn)
        row2.addStretch()
        root.addLayout(row2)

        # --- Sonuç tablosu ---
        self.table = QTableWidget(0, 3)
        self.table.setHorizontalHeaderLabels(["Dosya", "Satır", "İçerik"])
        self.table.horizontalHeader().setSectionResizeMode(0, QHeaderView.ResizeToContents)
        self.table.horizontalHeader().setSectionResizeMode(2, QHeaderView.Stretch)
        self.table.setEditTriggers(QTableWidget.NoEditTriggers)
        root.addWidget(self.table, 1)

        # --- Durum etiketi ---
        self.status = QLabel("Hazır.")
        self.status.setStyleSheet("color: #555;")
        root.addWidget(self.status)

        # --- Değiştirme bölümü ---
        row3 = QHBoxLayout()
        row3.addWidget(QLabel("Yeni metin:"))
        self.replace_edit = QLineEdit()
        self.replace_edit.setPlaceholderText("bulunan kelimenin yerine ne yazılsın")
        row3.addWidget(self.replace_edit, 3)
        self.preview_btn = QPushButton("Önizle")
        self.preview_btn.clicked.connect(lambda: self.on_replace(write=False))
        row3.addWidget(self.preview_btn)
        self.apply_btn = QPushButton("Değiştir (yaz)")
        self.apply_btn.clicked.connect(lambda: self.on_replace(write=True))
        row3.addWidget(self.apply_btn)
        root.addLayout(row3)

        # Değiştirme önizleme alanı
        self.replace_out = QPlainTextEdit()
        self.replace_out.setReadOnly(True)
        self.replace_out.setMaximumHeight(140)
        self.replace_out.setPlaceholderText("Değiştirme önizlemesi burada görünür...")
        root.addWidget(self.replace_out)

    # --- Olaylar ---

    def on_browse(self):
        folder = QFileDialog.getExistingDirectory(self, "Klasör seç", self.folder_edit.text())
        if folder:
            self.folder_edit.setText(folder)

    def on_search(self):
        pattern = self.pattern_edit.text().strip()
        folder = self.folder_edit.text().strip()
        if not pattern:
            QMessageBox.warning(self, "Eksik", "Lütfen aranacak bir kelime gir.")
            return
        if not os.path.isdir(folder):
            QMessageBox.warning(self, "Hata", "Geçerli bir klasör seç.")
            return
        self.table.setRowCount(0)
        self.status.setText("Aranıyor...")
        self.search_btn.setEnabled(False)

        self.worker = SearchWorker(
            pattern, folder, self.case_box.isChecked(), self.ext_edit.text(),
            self.word_box.isChecked(), self.fixed_box.isChecked())
        self.worker.done.connect(self.on_results)
        self.worker.start()

    def on_results(self, rows, error):
        self.search_btn.setEnabled(True)
        if error:
            self.status.setText(error)
            QMessageBox.critical(self, "Hata", error)
            return
        for path, line, text in rows:
            r = self.table.rowCount()
            self.table.insertRow(r)
            self.table.setItem(r, 0, QTableWidgetItem(path))
            self.table.setItem(r, 1, QTableWidgetItem(str(line)))
            self.table.setItem(r, 2, QTableWidgetItem(text))
        n_files = len({row[0] for row in rows})
        self.status.setText(f"{n_files} dosyada {len(rows)} eşleşme bulundu.")

    def on_replace(self, write):
        pattern = self.pattern_edit.text().strip()
        folder = self.folder_edit.text().strip()
        repl = self.replace_edit.text()
        if not pattern or not os.path.isdir(folder):
            QMessageBox.warning(self, "Eksik", "Önce aranacak kelime ve geçerli bir klasör gir.")
            return
        if write:
            ok = QMessageBox.question(
                self, "Onay",
                f"'{pattern}' → '{repl}' değişikliği tüm dosyalara YAZILACAK.\n"
                "(.bak yedeği alınacak.) Devam edilsin mi?",
                QMessageBox.Yes | QMessageBox.No)
            if ok != QMessageBox.Yes:
                return

        args = ["-replace", repl, "--no-color"]
        if self.case_box.isChecked():
            args.append("-i")
        if self.word_box.isChecked():
            args.append("-word")
        if self.fixed_box.isChecked():
            args.append("-F")
        if write:
            args += ["-w", "-backup"]
        args += [pattern, folder]
        try:
            out, _ = run_qgrep(args)
            self.replace_out.setPlainText(out or "(eşleşme yok)")
            self.status.setText("Değişiklik yazıldı." if write else "Önizleme hazır (henüz yazılmadı).")
        except Exception as e:
            QMessageBox.critical(self, "Hata", str(e))


if __name__ == "__main__":
    app = QApplication(sys.argv)
    win = MainWindow()
    win.show()
    sys.exit(app.exec_())
